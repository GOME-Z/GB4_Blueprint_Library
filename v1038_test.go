package main

import (
	"bytes"
	"os"
	"testing"
)

const guidSamplePath = "/home/hatch/workspace/user/files/GUNDAMBREAKER4-45292ea8.sav"

func loadGUIDSample(t *testing.T) ([]byte, Section) {
	t.Helper()
	data, err := os.ReadFile(guidSamplePath)
	if err != nil {
		t.Skipf("サンプルなし: %v", err)
	}
	sec, err := locateSection(data)
	if err != nil {
		t.Fatalf("セクション検出失敗: %v", err)
	}
	return data, sec
}

func TestGUIDInventoryAndParts(t *testing.T) {
	data, sec := loadGUIDSample(t)
	byID, owned := parseInventory(data)
	total := 0
	for _, v := range byID {
		total += len(v)
	}
	t.Logf("所持個体 %d件 / ID %d種", total, len(byID))
	if total < 3000 {
		t.Fatalf("所持個体が少なすぎる: %d", total)
	}
	for _, rec := range sec.Records {
		raw := data[rec.Start:rec.End]
		parts := blueprintGUIDParts(raw)
		mis := analyzeGUIDMismatch(raw, byID)
		t.Logf("slot%d %q パーツ%d件 不一致%d件", rec.Index, rec.Name, len(parts), mis)
		for _, p := range parts {
			t.Logf("  %s %s owned=%v", p.label, p.id, owned[p.guid])
		}
	}
}

func TestGUIDRemapMewtwo(t *testing.T) {
	data, sec := loadGUIDSample(t)
	byID, owned := parseInventory(data)
	var mewtwo, same []byte
	var mewtwoName string
	for _, rec := range sec.Records {
		if rec.Index == 6 {
			mewtwo = data[rec.Start:rec.End]
			mewtwoName = rec.Name
		}
		if rec.Index == 0 {
			same = data[rec.Start:rec.End]
		}
	}
	if mewtwo == nil || same == nil {
		t.Fatal("スロット0/6が見つからない")
	}
	// 同セーブ由来は無変更
	res := remapBlueprintGUIDs(same, "same", byID, owned)
	if res.mismatch != 0 || !bytes.Equal(res.raw, same) {
		t.Fatalf("同セーブ由来で不一致%d件/変更あり", res.mismatch)
	}
	// ミュウツー: 未所持バックパック HG_0186 以外は張り替え成功
	res = remapBlueprintGUIDs(mewtwo, mewtwoName, byID, owned)
	t.Logf("ミュウツー 不一致%d 成功%d 失敗%v", res.mismatch, res.remapped, res.failures)
	if res.mismatch == 0 || res.remapped == 0 {
		t.Fatal("張り替えが起きていない")
	}
	foundBackpackFail := false
	for _, f := range res.failures {
		if f.PartID == "HG_0186" {
			foundBackpackFail = true
		}
	}
	if !foundBackpackFail {
		t.Fatalf("未所持バックパック HG_0186 が失敗一覧にない: %v", res.failures)
	}
	// 張り替え後は失敗分を除き全GUIDが所持一覧にある
	after := analyzeGUIDMismatch(res.raw, byID)
	if after != len(res.failures) {
		t.Fatalf("張り替え後不一致%d件、失敗%d件と一致しない", after, len(res.failures))
	}
	// BP GUIDが検証セーブと同じ張り替え先になるかは問わないが、
	// 全BPが所持GUIDになっていること
	for _, p := range blueprintGUIDParts(res.raw) {
		if p.isBP && !owned[p.guid] {
			t.Fatalf("BP %s が未張り替え", p.id)
		}
	}
}

func TestChooseInstanceLevelAndGUID(t *testing.T) {
	mk := func(exp int64, first byte) invInstance {
		var g [16]byte
		g[0] = first
		return invInstance{id: "HG_0001", guid: g, exp: exp}
	}
	// 最高レベル（経験値最大）
	if got := chooseInstance([]invInstance{mk(10, 1), mk(712, 9), mk(36, 2)}); got.exp != 712 {
		t.Fatalf("最高レベル選択失敗: %+v", got)
	}
	// 同列ならGUID辞書順最小
	if got := chooseInstance([]invInstance{mk(712, 9), mk(712, 3), mk(712, 7)}); got.guid[0] != 3 {
		t.Fatalf("同列GUID最小選択失敗: %+v", got)
	}
	// 候補1件
	if got := chooseInstance([]invInstance{mk(0, 5)}); got.guid[0] != 5 {
		t.Fatalf("候補1件失敗: %+v", got)
	}
}

func TestGUIDExportFlow(t *testing.T) {
	data, sec := loadGUIDSample(t)
	// スロット6を削除したセーブコピーと、ミュウツーのライブラリファイル
	pos := -1
	var mewtwo []byte
	for i, rec := range sec.Records {
		if rec.Index == 6 {
			pos = i
			mewtwo = data[rec.Start:rec.End]
		}
	}
	if pos < 0 {
		t.Fatal("スロット6なし")
	}
	deleted, _, err := buildDeletedSave(data, sec, pos)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	lib := Library{Folder: dir}
	if err := os.WriteFile(dir+"/mewtwo.gb4bp", mewtwo, 0644); err != nil {
		t.Fatal(err)
	}
	saveCopy := dir + "/save.sav"
	write := func() {
		if err := os.WriteFile(saveCopy, deleted, 0644); err != nil {
			t.Fatal(err)
		}
	}
	// 1. 確認待ち: 書き込まれない
	write()
	res, err := lib.exportToSaveGUID(saveCopy, []string{"mewtwo.gb4bp"}, nil)
	if err != nil || !res.NeedsConfirm || res.Mismatch != 18 {
		t.Fatalf("確認待ちにならない: %+v err=%v", res, err)
	}
	if got, _ := os.ReadFile(saveCopy); !bytes.Equal(got, deleted) {
		t.Fatal("確認待ちでセーブが変更された")
	}
	// 2. no: そのまま書き戻し（不一致18件のまま）
	write()
	no := false
	res, err = lib.exportToSaveGUID(saveCopy, []string{"mewtwo.gb4bp"}, &no)
	if err != nil || res.Backup == "" || res.Summary != "" {
		t.Fatalf("no書き戻し失敗: %+v err=%v", res, err)
	}
	// 3. yes: 張り替え16成功・失敗2（v1.0.44で抽出漏れ1件解消）（未所持バックパック＋
	// 同一ID武器2枠で候補1個体の所持個体不足、v1.0.41）
	write()
	yes := true
	res, err = lib.exportToSaveGUID(saveCopy, []string{"mewtwo.gb4bp"}, &yes)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("summary: %s", res.Summary)
	if res.Summary == "" {
		t.Fatal("結果表示がない")
	}
	out, _ := os.ReadFile(saveCopy)
	sec2, err := locateSection(out)
	if err != nil || len(sec2.Records) != len(sec.Records) {
		t.Fatalf("書き戻し後レコード数異常: %v", err)
	}
	byID2, _ := parseInventory(out)
	for _, rec := range sec2.Records {
		if rec.Index == 6 {
			if n := analyzeGUIDMismatch(out[rec.Start:rec.End], byID2); n != 2 {
				t.Fatalf("張り替え後不一致%d件（未所持＋個体不足の2件のはず）", n)
			}
		}
	}
	// ライブラリファイルは変更されていない
	if got, _ := os.ReadFile(dir + "/mewtwo.gb4bp"); !bytes.Equal(got, mewtwo) {
		t.Fatal("ライブラリファイルが変更された")
	}
}
