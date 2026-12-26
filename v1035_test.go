package main

// v1.0.35: CSV言語コード厳格化＋简体中文(zh-Hans)追加＋BPタブ表示変更。
// - 未知の言語コード（zh単独・fr等）の行は読み飛ばし、日本語へ
//   混入して ja 行を上書きしない。読み飛ばしは件数・コード内訳で集計。
// - zh-Hans を4つ目の言語として追加（zh-CN・zh-SG はエイリアス）。
// - BPタブのラベルは BP1〜BP8 のみ。パーツ名はタブ内表示のみ。

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseCSVLangStrict(t *testing.T) {
	accept := map[string]string{
		"ja": langJA, "JA": langJA, "en": langEN, "EN": langEN,
		"zh-Hant": langZHHant, "zh-hant": langZHHant,
		"zh-TW": langZHHant, "zh-HK": langZHHant,
		"zh-Hans": langZHHans, "zh-hans": langZHHans,
		"zh-CN": langZHHans, "zh-SG": langZHHans,
		" ja ": langJA,
	}
	for in, want := range accept {
		got, ok := parseCSVLang(in)
		if !ok || got != want {
			t.Errorf("parseCSVLang(%q) = %q,%v want %q,true", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "zh", "fr", "ko", "ja-JP", "en-US", "zh-Hant-TW", "language"} {
		if got, ok := parseCSVLang(in); ok {
			t.Errorf("parseCSVLang(%q) = %q,true want unknown", in, got)
		}
	}
}

// ダミーCSV混在（HsuのCSVは使わない）: 未知コード行が ja を上書きしないこと、
// 読み飛ばし集計、複数ファイルの後勝ち上書き（名前が異なる重複）の件数。
func TestCSVUnknownLangSkipped(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LOCALAPPDATA", dir)
	// csvFolder側（先に読まれる）
	first := filepath.Join(dir, "first.csv")
	dummy1 := "language,id,name\n" + // ヘッダーは読み飛ばしに数えない
		"ja,HG_8002,JA-NAME-8002\n" +
		"en,HG_8002,EN-NAME-8002\n" +
		"zh-Hant,HG_8002,HANT-NAME-8002\n" +
		"zh-Hans,HG_8002,HANS-NAME-8002\n" +
		"zh,HG_8002,ZH-UNKNOWN\n" + // 未知: 読み飛ばし
		"fr,HG_8002,FR-UNKNOWN\n" + // 未知: 読み飛ばし
		"zh-CN,HG_8003,HANS-ALIAS-8003\n" + // zh-Hansエイリアス
		"zh-TW,HG_8004,HANT-ALIAS-8004\n" + // zh-Hantエイリアス
		"HG_0001,LEGACY-JA-0001\n" // 旧2列 = ja
	if err := os.WriteFile(first, []byte(dummy1), 0o644); err != nil {
		t.Fatal(err)
	}
	// ライブラリ側（後に読まれ、後勝ち）
	libDir := filepath.Join(dir, "GB4_Blueprint_Library", "library")
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dummy2 := "ja,HG_8002,JA-NAME-8002-OVERWRITE\n" + // 名前が異なる重複 → 上書き1件
		"ja,HG_8005,SAME-NAME\n" +
		"ja,HG_8005,SAME-NAME\n" + // 同名重複は上書き件数に数えない
		"ko,HG_8002,KO-UNKNOWN\n" // 未知: 読み飛ばし
	if err := os.WriteFile(filepath.Join(libDir, "part_names.csv"), []byte(dummy2), 0o644); err != nil {
		t.Fatal(err)
	}

	oldFolder, oldNames := csvFolder, partNames
	defer func() { csvFolder, partNames = oldFolder, oldNames; setLang(langJA) }()
	csvFolder = first
	partNames = loadPartNames()

	if len(csvLoadedFiles) != 2 {
		t.Fatalf("csvLoadedFiles = %v", csvLoadedFiles)
	}
	wantCounts := map[string]int{langJA: 5, langEN: 1, langZHHant: 2, langZHHans: 2}
	for lang, want := range wantCounts {
		if csvLoadedCounts[lang] != want {
			t.Errorf("csvLoadedCounts[%s] = %d, want %d (all=%v)", lang, csvLoadedCounts[lang], want, csvLoadedCounts)
		}
	}
	if csvSkippedCount != 3 || csvSkippedByCode["zh"] != 1 ||
		csvSkippedByCode["fr"] != 1 || csvSkippedByCode["ko"] != 1 {
		t.Errorf("skipped = %d %v, want 3 {zh:1 fr:1 ko:1}", csvSkippedCount, csvSkippedByCode)
	}
	if csvOverwriteDiffCount != 1 {
		t.Errorf("csvOverwriteDiffCount = %d, want 1", csvOverwriteDiffCount)
	}
	// 各言語の名前が他言語・未知コード行に汚染されていないこと
	cases := map[string]string{
		langJA:     "JA-NAME-8002-OVERWRITE（HG_8002）",
		langEN:     "EN-NAME-8002（HG_8002）",
		langZHHant: "HANT-NAME-8002（HG_8002）",
		langZHHans: "HANS-NAME-8002（HG_8002）",
	}
	for lang, want := range cases {
		if err := setLang(lang); err != nil {
			t.Fatal(err)
		}
		if got := partDisplayName("HG_8002"); got != want {
			t.Errorf("%s HG_8002 = %q, want %q", lang, got, want)
		}
	}
	// エイリアスと旧2列
	setLang(langZHHans)
	if got := partDisplayName("HG_8003"); got != "HANS-ALIAS-8003（HG_8003）" {
		t.Errorf("zh-CN alias = %q", got)
	}
	if got := partDisplayName("HG_0001"); got != "HG_0001" {
		t.Errorf("legacy row must not leak into zh-Hans: %q", got)
	}
	setLang(langZHHant)
	if got := partDisplayName("HG_8004"); got != "HANT-ALIAS-8004（HG_8004）" {
		t.Errorf("zh-TW alias = %q", got)
	}
	setLang(langJA)
	if got := partDisplayName("HG_0001"); got != "LEGACY-JA-0001（HG_0001）" {
		t.Errorf("legacy ja = %q", got)
	}
	// zh-Hans選択が config.json に保存される
	setLang(langZHHans)
	if got := loadAppConfig().Language; got != langZHHans {
		t.Errorf("config language = %q, want zh-Hans", got)
	}
	setLang(langJA)
}

// 辞書の全キーに简体中文訳があること（空でないこと）。
func TestDictHasZhHans(t *testing.T) {
	for ja, pair := range i18nDict {
		if pair[2] == "" { // enは「件」等で意図的に空の場合がある
			t.Errorf("辞書 %q に简体中文訳がない: %q", ja, pair)
		}
	}
	if !strings.Contains(indexHTML, `<option value="zh-Hans">简体中文</option>`) {
		t.Error("言語セレクタに简体中文がない")
	}
	if !strings.Contains(indexHTML, "csvSkippedByCode") ||
		!strings.Contains(indexHTML, "' zh-Hans:'") {
		t.Error("CSVステータスに zh-Hans 件数・読み飛ばし表示がない")
	}
}

// BPタブは BP1〜BP8 のみで、パーツ名はタブ内（bpInfo/decalラベル）のみ。
func TestBPTabLabelOnly(t *testing.T) {
	if strings.Contains(indexHTML, "'BP'+(bpTabs.length+1)+' '") {
		t.Error("JSのBPタブ名にパーツ名が付いている")
	}
	if !strings.Contains(indexHTML, "bpTabs.push('BP'+(bpTabs.length+1));") {
		t.Error("JSのBPタブ名が BPn のみになっていない")
	}
	// 合成レコード: BpHG_Dco002 + 有効なペイントスロット
	raw := make([]byte, 4096)
	copy(raw, "BpHG_Dco002")
	slot := len("BpHG_Dco002") + 6
	raw[slot+3] = 100
	binary.LittleEndian.PutUint32(raw[slot+4:], math.Float32bits(0.5))  // roughness
	binary.LittleEndian.PutUint32(raw[slot+8:], 1)                      // marker
	binary.LittleEndian.PutUint32(raw[slot+12:], math.Float32bits(0.5)) // metallic

	oldNames := partNames
	defer func() { partNames = oldNames; setLang(langJA) }()
	partNames = map[string]map[string]string{
		langJA: {"BpHG_Dco002": "DUMMY-BP-NAME"}, langEN: {}, langZHHant: {}, langZHHans: {},
	}
	setLang(langJA)
	bps := bpBlocks(raw)
	if len(bps) != 1 {
		t.Fatalf("bpBlocks = %d件", len(bps))
	}
	if bps[0].tab != "BP1" {
		t.Errorf("bp tab = %q, want BP1", bps[0].tab)
	}
	if bps[0].name != "DUMMY-BP-NAME" {
		t.Errorf("bp name = %q", bps[0].name)
	}
	for _, line := range bpPaintDisplay(raw) {
		if !strings.HasPrefix(line, "BP1|") {
			t.Errorf("bpPaint line tab = %q", line)
		}
	}
	for _, f := range collectEditFields(raw) {
		if strings.Contains(f.Tab, "DUMMY-BP-NAME") {
			t.Errorf("edit field tab contains part name: %q", f.Tab)
		}
	}
	// デカール所属: ラベル（タブ内）には名前、タブ名は BP1 のみ
	label, tab := partLabelIn(nil, bps, bps[0].start+10)
	if tab != "BP1" || label != "BP1 DUMMY-BP-NAME" {
		t.Errorf("partLabelIn = %q,%q", label, tab)
	}
	// パーツ一覧（タブ内bpInfoの元）には名前が入る
	parts, _, _, _, _ := extractDetail(raw)
	found := false
	for _, p := range parts {
		if strings.Contains(p, "DUMMY-BP-NAME") && strings.Contains(p, "BpHG_Dco002") {
			found = true
		}
	}
	if !found {
		t.Errorf("partsにBP名がない: %v", parts)
	}
}
