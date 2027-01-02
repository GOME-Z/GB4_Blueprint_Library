package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"
)

// シェア取り込みの空サムネイルは、ゲーム保存サムネイルと同じ
// チェックサム無しzstdフレーム（ヘッダーバイト a0）であること。
// 真正サムネイル623件は全てチェックサム無しだった（2027-01-02）。
func TestBlankThumbnailFrameFormat(t *testing.T) {
	thumb, err := blankThumbnail()
	if err != nil {
		t.Fatal(err)
	}
	if len(thumb) < 5 || thumb[4] != 0xa0 {
		t.Fatalf("blank thumbnail frame header = % x, want a0 at byte 4", thumb)
	}
	dec, err := zstdDecoder.DecodeAll(thumb, nil)
	if err != nil || len(dec) != thumbW*thumbH*4 {
		t.Fatalf("blank thumbnail decode: len=%d err=%v", len(dec), err)
	}
}

// GUID抽出の全ブロック回帰（v1.0.44）。
// 旧実装はメイン末尾フィールド=1で4バイトずれ（まほぽよ頭、
// セーブ認識不能の原因・実機確定）、次スロットが空（None）だと
// バックパック・武器がゼロGUID扱いで張り替えから漏れていた。
// 代表サンプル全設計図で、メイン／武器／盾の全ブロックが
// 非ゼロGUIDを抽出でき、BPも抽出できることを数えて確認する。
func TestGUIDExtractionAllBlocksV1044(t *testing.T) {
	paths := []string{
		guidSamplePath,
		onipurinSamplePath,
		"/home/hatch/workspace/user/files/GUNDAMBREAKER4-e4ceea71.sav",
		"/home/hatch/workspace/user/files/GUNDAMBREAKER4_0_8ktc.sav",
		"/home/hatch/workspace/user/files/GUNDAMBREAKER4_from_ps5_can_start_0_yjjg.sav",
		"/home/hatch/workspace/user/files/GUNDAMBREAKER4_from_steam_cannot_start.sav",
	}
	totalBlocks, totalParts := 0, 0
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Skipf("サンプルなし: %v", err)
		}
		sec, err := locateSection(data)
		if err != nil {
			t.Fatalf("%s: セクション検出失敗: %v", path, err)
		}
		for _, rec := range sec.Records {
			raw := data[rec.Start:rec.End]
			blocks := partBlocks(raw)
			bps := bpBlocks(raw)
			firstBP := len(raw)
			if len(bps) > 0 {
				firstBP = bps[0].start
			}
			for _, b := range blocks {
				end := b.end
				if end > firstBP {
					end = firstBP
				}
				g, ok := blockGUID(raw, b.start, end, false)
				if !ok || g == zeroGUID {
					t.Errorf("%s slot%d %q %s %s: GUID抽出失敗 ok=%v zero=%v",
						path, rec.Index, rec.Name, b.tab, b.id, ok, g == zeroGUID)
				}
				totalBlocks++
			}
			for i, bp := range bps {
				end := len(raw)
				if i+1 < len(bps) {
					end = bps[i+1].start
				}
				if _, ok := blockGUID(raw, bp.start, end, true); !ok {
					t.Errorf("%s slot%d %q %s %s: BP GUID抽出失敗",
						path, rec.Index, rec.Name, bp.tab, bp.id)
				}
				totalBlocks++
			}
			totalParts += len(blueprintGUIDParts(raw))
		}
	}
	t.Logf("全ブロック %d件、GUIDパーツ %d件", totalBlocks, totalParts)
	if totalBlocks == 0 {
		t.Fatal("ブロックが1件もない")
	}
}

// まほぽよ再現: 次スロットが空（射撃×2・近接2・盾がNone）の
// バックパック HF_0046 と近接武器 EqHG_Crw800 が抽出・張り替え
// できること。書き戻し後セーブの頭は旧版でフィールドが上書き
// 済みのため対象外（抽出失敗になるのが正しい）。
func TestMahopoyoBackpackWeaponGUID(t *testing.T) {
	after, err := os.ReadFile("/home/hatch/workspace/user/files/GUNDAMBREAKER4_1_6ipu.sav")
	if err != nil {
		t.Skipf("サンプルなし: %v", err)
	}
	before, err := os.ReadFile("/home/hatch/workspace/user/files/GUNDAMBREAKER4_0_8ktc.sav")
	if err != nil {
		t.Skipf("サンプルなし: %v", err)
	}
	sec, err := locateSection(after)
	if err != nil {
		t.Fatal(err)
	}
	var raw []byte
	for _, rec := range sec.Records {
		if rec.Index == 0 {
			raw = after[rec.Start:rec.End]
		}
	}
	if raw == nil {
		t.Fatal("まほぽよ（スロット0）が無い")
	}
	byID, owned := parseInventory(before)
	parts := blueprintGUIDParts(raw)
	seen := map[string]bool{}
	for _, p := range parts {
		seen[p.id] = true
	}
	for _, id := range []string{"HF_0046", "EqHG_Crw800"} {
		if !seen[id] {
			t.Fatalf("%s がGUIDパーツに無い（抽出漏れ）", id)
		}
	}
	res := remapBlueprintGUIDs(raw, "まほぽよ", byID, owned)
	for _, p := range blueprintGUIDParts(res.raw) {
		if p.id == "HF_0046" || p.id == "EqHG_Crw800" {
			if !guidMatchesPart(p, byID) {
				t.Errorf("%s 張り替え後も同一ID所持個体と不一致", p.id)
			}
		}
	}
	for _, f := range res.failures {
		if f.PartID == "HF_0046" || f.PartID == "EqHG_Crw800" {
			t.Errorf("%s が失敗一覧にある: %s", f.PartID, f.Reason)
		}
	}
}

// メイン末尾フィールド=1でもGUID位置がずれないこと（まほぽよ頭の
// 直接再現）。真正設計図の頭GUIDを外国GUIDに替え、フィールドを1に
// して抽出・張り替えし、フィールドが上書きされないことを確認する。
func TestMainFieldOneGUIDNotShifted(t *testing.T) {
	data, sec := loadGUIDSample(t)
	byID, owned := parseInventory(data)
	var raw []byte
	for _, rec := range sec.Records {
		if rec.Index == 0 {
			raw = append([]byte(nil), data[rec.Start:rec.End]...)
		}
	}
	if raw == nil {
		t.Fatal("スロット0が無い")
	}
	blocks := partBlocks(raw)
	head := blocks[0]
	end := head.end // 次ブロック（胴体）ID開始
	foreign := [16]byte{0xc0, 0xef, 0xf4, 0x9e, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	copy(raw[end-28:end-12], foreign[:])
	binary.LittleEndian.PutUint32(raw[end-12:end-8], 1) // フィールド=1
	g, ok := blockGUID(raw, head.start, end, false)
	if !ok || g != foreign {
		t.Fatalf("頭GUID抽出 = %x ok=%v、外国GUIDと不一致", g, ok)
	}
	res := remapBlueprintGUIDs(raw, "test", byID, owned)
	if got := i32(res.raw, end-12); got != 1 {
		t.Fatalf("張り替え後に末尾フィールドが上書きされた: %d", got)
	}
	if bytes.Contains(res.raw[head.start:end], foreign[:]) {
		t.Fatal("外国GUIDが頭ブロックに残っている")
	}
	for _, p := range blueprintGUIDParts(res.raw) {
		if p.label == head.tab && !guidMatchesPart(p, byID) {
			t.Fatal("頭が同一ID所持個体へ張り替えられていない")
		}
	}
}
