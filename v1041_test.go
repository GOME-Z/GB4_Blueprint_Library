package main

import (
	"os"
	"testing"
)

// v1.0.41: 同一パーツID複数枠（武器2枠等）を同じ最良個体へ寄せると
// ゲーム内で「選択されていない」表示になる（Hsu実機報告、31 Dec 2026）。
// 異なる外国GUIDには異なる所持個体を割り当て、不足分は失敗一覧へ。

func loadSlot(t *testing.T, path string, slot int) ([]byte, map[string][]invInstance, map[[16]byte]bool) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("サンプルなし: %v", err)
	}
	sec, err := locateSection(data)
	if err != nil {
		t.Fatal(err)
	}
	byID, owned := parseInventory(data)
	for _, rec := range sec.Records {
		if rec.Index == slot {
			return data[rec.Start:rec.End], byID, owned
		}
	}
	t.Fatalf("スロット%dなし", slot)
	return nil, nil, nil
}

func partsByID(raw []byte, id string) []guidPart {
	var out []guidPart
	for _, p := range blueprintGUIDParts(raw) {
		if p.id == id {
			out = append(out, p)
		}
	}
	return out
}

// 外国GUIDの同一ID武器2枠（チコリータ EqHG_Lrw503×2、候補2）→別個体。
func TestGUIDRemapSameIDWeaponsDistinct(t *testing.T) {
	raw, byID, owned := loadSlot(t, onipurinSamplePath, 13)
	before := partsByID(raw, "EqHG_Lrw503")
	if len(before) != 2 || before[0].guid == before[1].guid {
		t.Fatalf("前提崩れ: %+v", before)
	}
	res := remapBlueprintGUIDs(raw, "チコリータ", byID, owned)
	after := partsByID(res.raw, "EqHG_Lrw503")
	if after[0].guid == after[1].guid {
		t.Fatal("同一ID武器2枠が同じGUIDへ張り替えられた")
	}
	for _, p := range after {
		if !guidMatchesPart(p, byID) {
			t.Fatalf("武器 %s が同一ID所持個体と不一致", p.id)
		}
	}
}

// 旧版で潰れた分（おにプリン EqHG_Lrw146×2 同一所持GUID）も不一致として
// 検出し、2枠目を別個体へ振り直す。BP共有は対象外のまま。
func TestGUIDRemapRepairsCollapsedWeapons(t *testing.T) {
	raw, byID, owned := loadSlot(t, onipurinSamplePath, 12)
	before := partsByID(raw, "EqHG_Lrw146")
	if len(before) != 2 || before[0].guid != before[1].guid {
		t.Fatalf("前提崩れ: %+v", before)
	}
	res := remapBlueprintGUIDs(raw, "おにプリン", byID, owned)
	after := partsByID(res.raw, "EqHG_Lrw146")
	if after[0].guid == after[1].guid {
		t.Fatal("潰れた武器2枠が振り直されていない")
	}
	for _, p := range after {
		if !guidMatchesPart(p, byID) {
			t.Fatalf("武器 %s が同一ID所持個体と不一致", p.id)
		}
	}
	// BP4/BP5 の同一GUID共有は維持される
	bp := partsByID(res.raw, "BpHG_Lrw026")
	if len(bp) != 2 || bp[0].guid != bp[1].guid {
		t.Fatalf("BP共有が壊れた: %+v", bp)
	}
}

// 個体不足（ミュウツー EqHG_Lrw043×2、候補1）: 1枠成功、もう1枠は
// 重ねずに「所持個体不足」で失敗一覧へ。
func TestGUIDRemapInsufficientInstances(t *testing.T) {
	raw, byID, owned := loadSlot(t, guidSamplePath, 6)
	if len(byID["EqHG_Lrw043"]) != 1 {
		t.Skipf("候補数前提崩れ: %d", len(byID["EqHG_Lrw043"]))
	}
	res := remapBlueprintGUIDs(raw, "ミュウツー", byID, owned)
	found := false
	for _, f := range res.failures {
		if f.PartID == "EqHG_Lrw043" && f.Reason == tr("所持個体不足") {
			found = true
		}
	}
	if !found {
		t.Fatalf("所持個体不足が失敗一覧にない: %v", res.failures)
	}
	after := partsByID(res.raw, "EqHG_Lrw043")
	if len(after) == 2 && after[0].guid == after[1].guid {
		t.Fatal("個体不足なのに同じGUIDへ重ねられた")
	}
	if n := analyzeGUIDMismatch(res.raw, byID); n != len(res.failures) {
		t.Fatalf("張り替え後不一致%d件、失敗%d件と一致しない", n, len(res.failures))
	}
}
