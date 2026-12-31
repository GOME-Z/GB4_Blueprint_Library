package main

import (
	"os"
	"testing"
)

// サキエルBP8（最後のBP、GUID直後が [00×8][02 00 00 00]… 形式）が
// 抽出・張り替え対象になること。v1.0.38ではゼロ埋め探索が漏れていた。
func TestGUIDLastBPSachiel(t *testing.T) {
	data, err := os.ReadFile("/home/hatch/workspace/user/files/GUNDAMBREAKER4-e4ceea71.sav")
	if err != nil {
		t.Skipf("サンプルなし: %v", err)
	}
	sec, err := locateSection(data)
	if err != nil {
		t.Fatal(err)
	}
	byID, owned := parseInventory(data)
	// 全設計図でBPブロック数と抽出BP数が一致すること
	for _, rec := range sec.Records {
		raw := data[rec.Start:rec.End]
		bps := bpBlocks(raw)
		n := 0
		for _, p := range blueprintGUIDParts(raw) {
			if p.isBP {
				n++
			}
		}
		if n != len(bps) {
			t.Fatalf("slot%d %q BPブロック%d件中%d件しか抽出できない", rec.Index, rec.Name, len(bps), n)
		}
	}
	// サキエル（slot8）BP8 = BpHG_Dco036、外国GUID→所持個体へ張り替え
	var sachiel []byte
	for _, rec := range sec.Records {
		if rec.Index == 8 {
			sachiel = data[rec.Start:rec.End]
		}
	}
	if sachiel == nil {
		t.Fatal("スロット8（サキエル）なし")
	}
	var bp8 *guidPart
	parts := blueprintGUIDParts(sachiel)
	for i := range parts {
		if parts[i].label == "BP8" {
			bp8 = &parts[i]
		}
	}
	if bp8 == nil {
		t.Fatal("BP8が抽出できない")
	}
	if bp8.id != "BpHG_Dco036" || owned[bp8.guid] {
		t.Fatalf("BP8想定外: %s owned=%v", bp8.id, owned[bp8.guid])
	}
	res := remapBlueprintGUIDs(sachiel, "サキエル", byID, owned)
	t.Logf("サキエル 不一致%d 成功%d 失敗%v", res.mismatch, res.remapped, res.failures)
	// BP8のみ成功、未所持の武器・盾5件は失敗として残る
	if res.remapped != 1 || len(res.failures) != 5 {
		t.Fatalf("張り替え結果想定外: 成功%d 失敗%d", res.remapped, len(res.failures))
	}
	for _, p := range blueprintGUIDParts(res.raw) {
		if p.isBP && !owned[p.guid] {
			t.Fatalf("張り替え後もBP %s %s が外国GUID", p.label, p.id)
		}
	}
	if after := analyzeGUIDMismatch(res.raw, byID); after != len(res.failures) {
		t.Fatalf("張り替え後不一致%d件、失敗%d件と一致しない", after, len(res.failures))
	}
}

// シェア復帰（v1.0.39）: セーブ内設計図のシェア出力→取り込み→
// 書き戻しでGUID張り替えフローが効くこと。ライブラリ設計図の
// シェア出力も往復できること。
func TestShareRestoreGUIDFlow(t *testing.T) {
	src := "/home/hatch/workspace/user/files/GUNDAMBREAKER4-e4ceea71.sav"
	data, err := os.ReadFile(src)
	if err != nil {
		t.Skipf("サンプルなし: %v", err)
	}
	sec, err := locateSection(data)
	if err != nil {
		t.Fatal(err)
	}
	pos := -1
	for i, rec := range sec.Records {
		if rec.Index == 8 {
			pos = i
		}
	}
	if pos < 0 {
		t.Fatal("サキエル（slot8）なし")
	}
	code, name, err := shareExportSave(src, pos)
	if err != nil || name != "サキエル" {
		t.Fatalf("シェア出力失敗: name=%q err=%v", name, err)
	}
	dir := t.TempDir()
	lib := Library{Folder: dir}
	gotName, err := lib.shareImport(code, "")
	if err != nil || gotName != "サキエル" {
		t.Fatalf("シェア取り込み失敗: name=%q err=%v", gotName, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("ライブラリ件数異常: %v %v", entries, err)
	}
	file := entries[0].Name()
	// ライブラリ設計図のシェア出力もできる
	code2, _, err := lib.shareExport(file)
	if err != nil || code2 == "" {
		t.Fatalf("ライブラリシェア出力失敗: %v", err)
	}
	// 書き戻し: GUID不一致で確認待ち→yesで張り替え（BP8含む）
	saveCopy := dir + "/save.sav"
	if err := os.WriteFile(saveCopy, data, 0644); err != nil {
		t.Fatal(err)
	}
	res, err := lib.exportToSaveGUID(saveCopy, []string{file}, nil)
	if err != nil || !res.NeedsConfirm || res.Mismatch != 6 {
		t.Fatalf("確認待ち想定外: %+v err=%v", res, err)
	}
	yes := true
	res, err = lib.exportToSaveGUID(saveCopy, []string{file}, &yes)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("summary: %s", res.Summary)
	out, _ := os.ReadFile(saveCopy)
	sec2, err := locateSection(out)
	if err != nil || len(sec2.Records) != len(sec.Records)+1 {
		t.Fatalf("書き戻し後レコード数異常: %v", err)
	}
	byID, owned := parseInventory(out)
	last := sec2.Records[len(sec2.Records)-1]
	raw := out[last.Start:last.End]
	for _, p := range blueprintGUIDParts(raw) {
		if p.isBP && !owned[p.guid] {
			t.Fatalf("シェア取り込み書き戻し後もBP %s %s が外国GUID", p.label, p.id)
		}
	}
	if n := analyzeGUIDMismatch(raw, byID); n != 5 {
		t.Fatalf("張り替え後不一致%d件（未所持武器・盾5件のみのはず）", n)
	}
}

// BP装着位置表示（v1.0.39）: 固定オフセット抽出ではパターン／デカール
// 等でブロック長が変わるBPの装着位置がずれて「位置コード204/0」と
// 誤表示されていた。6枠目（slot5「アマツマガツチ」）BP1〜5の
// スクリーンショット実測（31 Dec 2026）:
// BP1 龍頭型アンテナ=ボディ1真中, BP2 アームド・アーマーXC（右）=ボディ2左,
// BP3 同（左）=ボディ2右, BP4 ドラゴンヘッド（左）=ボディ1真中,
// BP5 角=レッグ1真中。
func TestBPAttachPositionSlot5(t *testing.T) {
	data, err := os.ReadFile("/home/hatch/workspace/user/files/GUNDAMBREAKER4-e4ceea71.sav")
	if err != nil {
		t.Skipf("サンプルなし: %v", err)
	}
	sec, err := locateSection(data)
	if err != nil {
		t.Fatal(err)
	}
	want := []int{6, 8, 7, 6, 25} // Body_1_C, Body_2_L, Body_2_R, Body_1_C, Leg_1_C
	for _, rec := range sec.Records {
		raw := data[rec.Start:rec.End]
		bps := bpBlocks(raw)
		for i, bp := range bps {
			end := len(raw)
			if i+1 < len(bps) {
				end = bps[i+1].start
			}
			off := bpAttachOffset(raw, bp, end)
			if off < 0 {
				t.Fatalf("slot%d BP%d %s 装着位置が抽出できない", rec.Index, i+1, bp.id)
			}
			code := int(raw[off])
			if _, ok := attachCodeIDs[code]; !ok {
				t.Fatalf("slot%d BP%d %s 未知の位置コード%d", rec.Index, i+1, bp.id, code)
			}
			if i+1 < len(bps) && off != end-61 {
				t.Fatalf("slot%d BP%d 装着位置オフセット%d、次ブロック-61=%dと不一致", rec.Index, i+1, off, end-61)
			}
			if rec.Index == 5 && i < len(want) && code != want[i] {
				t.Fatalf("6枠目BP%d 位置コード%d、スクリーンショット実測%dと不一致", i+1, code, want[i])
			}
			// 8枠目（slot7）BP4 A型センサー=ヘッド1真中（31 Dec 2026実測）
			if rec.Index == 7 && i == 3 && code != 1 {
				t.Fatalf("8枠目BP4 位置コード%d、スクリーンショット実測1（Head_1_C）と不一致", code)
			}
		}
	}
}
