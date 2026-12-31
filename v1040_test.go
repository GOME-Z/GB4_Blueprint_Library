package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// v1.0.40: デカール関節名 HG_6060_J_bodyExtra_180 の HG_6060 を
// パーツと誤認し、メイン枠がずれて実パーツ（腕・脚・バックパック）が
// GUID張り替えから漏れ、所持しているのに「パーツ未所持」と表示された
// （おにプリン、31 Dec 2026）。EqMG/EqSD武器とMGメインも未対応だった。
func TestPartIDMatchesExcludesJointNames(t *testing.T) {
	raw := []byte("\x18\x00\x00\x00HG_6060_J_bodyExtra_180\x00" +
		"\x08\x00\x00\x00HG_2003\x00" +
		"\x0d\x00\x00\x00EqMG_Crw522\x00" +
		"\x0e\x00\x00\x00EqSD_Shd003L\x00" +
		"\x08\x00\x00\x00MG_0001\x00")
	var ids []string
	for _, loc := range partIDMatches(raw) {
		ids = append(ids, string(raw[loc[0]:loc[1]]))
	}
	want := []string{"HG_2003", "EqMG_Crw522", "EqSD_Shd003L", "MG_0001"}
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
}

const onipurinSamplePath = "/home/hatch/workspace/user/files/D580DB20-08CA-40A3-82E7-882E1E4557B6-GUNDAMBREAKER4.sav"

func TestGUIDRemapOnipurin(t *testing.T) {
	data, err := os.ReadFile(onipurinSamplePath)
	if err != nil {
		t.Skipf("サンプルなし: %v", err)
	}
	sec, err := locateSection(data)
	if err != nil {
		t.Fatal(err)
	}
	byID, owned := parseInventory(data)
	var raw []byte
	for _, rec := range sec.Records {
		if rec.Index == 12 {
			raw = data[rec.Start:rec.End]
		}
	}
	if raw == nil {
		t.Fatal("スロット12なし")
	}
	parts := blueprintGUIDParts(raw)
	for _, p := range parts {
		if p.id == "HG_6060" {
			t.Fatalf("関節名をパーツと誤認: %+v", p)
		}
		t.Logf("%s %s owned=%v cand=%d", p.label, p.id, owned[p.guid], len(byID[p.id]))
	}
	res := remapBlueprintGUIDs(raw, "おにプリン", byID, owned)
	t.Logf("不一致%d 成功%d 失敗%v", res.mismatch, res.remapped, res.failures)
	// 腕・脚・バックパック・EqMG武器は所持個体へ張り替え成功する。
	// 盾 EqHG_Shd108 はこのセーブの所持一覧に実在しないため失敗1件のみ。
	if len(res.failures) != 1 || res.failures[0].PartID != "EqHG_Shd108" {
		t.Fatalf("失敗は盾のみのはず: %v", res.failures)
	}
	if after := analyzeGUIDMismatch(res.raw, byID); after != 1 {
		t.Fatalf("張り替え後不一致%d件（盾1件のみのはず）", after)
	}
}

// 失敗一覧は part_names.csv の名前で表示し、行がなければID。
func TestGUIDRemapSummaryUsesCSVName(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LOCALAPPDATA", dir)
	csvPath := filepath.Join(dir, "part_names.csv")
	if err := os.WriteFile(csvPath, []byte("ja,EqHG_Shd108,テスト盾\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldFolder, oldNames := csvFolder, partNames
	defer func() { csvFolder, partNames = oldFolder, oldNames }()
	csvFolder = csvPath
	partNames = loadPartNames()
	setLang(langJA)
	s := guidRemapSummary(3, []guidRemapFailure{
		{Blueprint: "おにプリン", Label: "盾", PartID: "EqHG_Shd108", Reason: tr("パーツ未所持")},
		{Blueprint: "おにプリン", Label: "脚", PartID: "HG_9999", Reason: tr("パーツ未所持")},
	})
	if !strings.Contains(s, "テスト盾（EqHG_Shd108）") {
		t.Fatalf("CSV名が表示されていない: %s", s)
	}
	if !strings.Contains(s, "HG_9999") {
		t.Fatalf("IDフォールバックがない: %s", s)
	}
}

// 全ブロックで抽出漏れゼロ: 各ブロックは非ゼロGUIDが抽出されるか、
// GUIDゼロ（スキル未紐付け等、末尾GUIDもゼロ）として明示的に除外される。
// 胴ブロックは関節名誤認でブロックが途中で切れ、デカール領域の
// バイト列をGUIDと誤認して「張り替え成功」扱いになっていたため、
// 実GUIDが外国GUIDのまま残っていた（おにプリン胴、31 Dec 2026）。
func TestGUIDExtractionNoMissingBlocks(t *testing.T) {
	paths := []string{onipurinSamplePath, guidSamplePath,
		"/home/hatch/workspace/user/files/GUNDAMBREAKER4-e4ceea71.sav"}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Skipf("サンプルなし: %v", err)
		}
		sec, err := locateSection(data)
		if err != nil {
			t.Fatal(err)
		}
		for _, rec := range sec.Records {
			raw := data[rec.Start:rec.End]
			blocks := partBlocks(raw)
			bps := bpBlocks(raw)
			firstBP := len(raw)
			if len(bps) > 0 {
				firstBP = bps[0].start
			}
			zero := 0
			for _, b := range blocks {
				end := b.end
				if end > firstBP {
					end = firstBP
				}
				g, ok := blockGUID(raw, b.start, end, false)
				if !ok {
					t.Errorf("%s slot%d %s %s: GUID抽出失敗", path, rec.Index, b.tab, b.id)
				}
				if g == zeroGUID {
					zero++
				}
			}
			for i, bp := range bps {
				end := len(raw)
				if i+1 < len(bps) {
					end = bps[i+1].start
				}
				g, ok := blockGUID(raw, bp.start, end, true)
				if !ok {
					t.Errorf("%s slot%d %s %s: BP GUID抽出失敗", path, rec.Index, bp.tab, bp.id)
				}
				if g == zeroGUID {
					zero++
				}
			}
			if got, want := len(blueprintGUIDParts(raw))+zero, len(blocks)+len(bps); got != want {
				t.Errorf("%s slot%d %q: 抽出%d+ゼロ%d != ブロック%d",
					path, rec.Index, rec.Name, len(blueprintGUIDParts(raw)), zero, want)
			}
		}
	}
}

// 武器検証: おにプリンの射撃・近接・盾全てで、張り替え後は
// GUIDが同一パーツIDの所持個体と一致すること（盾は未所持で失敗）。
// EqMG_Crw522 は EqHG_Crw101 個体のGUIDを参照していたため、
// GUID所持一致だけでは見逃されていた。
func TestGUIDRemapOnipurinWeapons(t *testing.T) {
	data, err := os.ReadFile(onipurinSamplePath)
	if err != nil {
		t.Skipf("サンプルなし: %v", err)
	}
	sec, err := locateSection(data)
	if err != nil {
		t.Fatal(err)
	}
	byID, owned := parseInventory(data)
	var raw []byte
	for _, rec := range sec.Records {
		if rec.Index == 12 {
			raw = data[rec.Start:rec.End]
		}
	}
	res := remapBlueprintGUIDs(raw, "おにプリン", byID, owned)
	weapons := 0
	for _, p := range blueprintGUIDParts(res.raw) {
		isWeapon := len(p.id) > 2 && p.id[:2] == "Eq"
		if !isWeapon {
			continue
		}
		weapons++
		t.Logf("武器 %s %s guid一致=%v", p.label, p.id, guidMatchesPart(p, byID))
		if p.id == "EqHG_Shd108" {
			if guidMatchesPart(p, byID) {
				t.Fatal("盾は未所持のはず")
			}
			continue
		}
		if !guidMatchesPart(p, byID) {
			t.Errorf("武器 %s %s が同一ID所持個体と不一致", p.label, p.id)
		}
	}
	if weapons != 5 {
		t.Fatalf("武器ブロック%d件（射撃2・近接2・盾1のはず）", weapons)
	}
}
