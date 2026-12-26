package main

import (
	"os"
	"path/filepath"
	"testing"
)

// ダミーCSV（確認済みの数件のみ）で3言語切替と旧2列互換を検証する。
func TestPartNamesI18n(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LOCALAPPDATA", dir)
	csvPath := filepath.Join(dir, "part_names.csv")
	dummy := "ja,HG_8001,HG ガンダム・エアリアル（頭）\n" +
		"en,HG_8001,HG Gundam Aerial (Head)\n" +
		"zh-Hant,HG_8001,HG 風靈鋼彈（頭部）\n" +
		"ja,Head_1_C,ヘッド1真中\n" +
		"en,Head_1_C,Head 1 Center\n" +
		"zh-Hant,Head_1_C,頭部1中央\n" +
		"HG_0001,HG ガンダム（頭）\n" // 旧2列 = ja
	if err := os.WriteFile(csvPath, []byte(dummy), 0o644); err != nil {
		t.Fatal(err)
	}
	oldFolder, oldNames := csvFolder, partNames
	defer func() { csvFolder, partNames = oldFolder, oldNames }()
	csvFolder = csvPath
	partNames = loadPartNames()

	if csvLoadedCounts[langJA] != 3 || csvLoadedCounts[langEN] != 2 || csvLoadedCounts[langZHHant] != 2 {
		t.Fatalf("counts = %v", csvLoadedCounts)
	}
	cases := []struct{ lang, want, wantAttach string }{
		{langJA, "HG ガンダム・エアリアル（頭）（HG_8001）", "ヘッド1真中"},
		{langEN, "HG Gundam Aerial (Head)（HG_8001）", "Head 1 Center"},
		{langZHHant, "HG 風靈鋼彈（頭部）（HG_8001）", "頭部1中央"},
	}
	for _, c := range cases {
		if err := setLang(c.lang); err != nil {
			t.Fatal(err)
		}
		if got := partDisplayName("HG_8001"); got != c.want {
			t.Errorf("%s partDisplayName = %q, want %q", c.lang, got, c.want)
		}
		if got := attachName(1); got != c.wantAttach {
			t.Errorf("%s attachName(1) = %q, want %q", c.lang, got, c.wantAttach)
		}
		// 内蔵名廃止: CSVに行がないパーツはIDのみ
		if got := partDisplayName("HG_8003"); got != "HG_8003" {
			t.Errorf("%s builtin leaked: %q", c.lang, got)
		}
		// 装着位置も行がなければ位置ID
		if got := attachName(2); got != "Head_2_R" {
			t.Errorf("%s attach fallback = %q", c.lang, got)
		}
	}
	// 旧2列は ja のみ。en ではID表示（他言語フォールバックなし）
	setLang(langJA)
	if got := partDisplayName("HG_0001"); got != "HG ガンダム（頭）（HG_0001）" {
		t.Errorf("legacy ja = %q", got)
	}
	setLang(langEN)
	if got := partDisplayName("HG_0001"); got != "HG_0001" {
		t.Errorf("legacy en should be ID only, got %q", got)
	}
	// 選択が config.json に保存される
	if got := loadAppConfig().Language; got != langEN {
		t.Errorf("config language = %q", got)
	}
	setLang(langJA)
}

func TestNormalizeLang(t *testing.T) {
	for in, want := range map[string]string{
		"": langJA, "ja": langJA, "en": langEN, "zh-Hant": langZHHant,
		"zh-TW": langZHHant, "zh-Hans": langZHHans, "zh-CN": langZHHans,
		"zh-SG": langZHHans, "fr": langJA, "zh": langJA,
	} {
		if got := normalizeLang(in); got != want {
			t.Errorf("normalizeLang(%q) = %q, want %q", in, got, want)
		}
	}
}
