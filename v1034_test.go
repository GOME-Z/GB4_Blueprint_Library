package main

// v1.0.34: 言語切替バグ修正の回帰テスト。
// v1.0.32/v1.0.33 では applyStaticI18n() が定義だけで未呼び出しだったため、
// 言語を切り替えても静的UIが日本語のままで、言語セレクタも日本語表示に
// 戻って見えた（サーバー側の言語切替自体は成功していた）。

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// 初期化時に applyStaticI18n() が refresh() より前に呼ばれること。
func TestApplyStaticI18nCalledAtInit(t *testing.T) {
	call := strings.Index(indexHTML, "\napplyStaticI18n();\n")
	if call < 0 {
		t.Fatal("indexHTML に初期化時の applyStaticI18n(); 呼び出しがない")
	}
	init := strings.Index(indexHTML, "\nrefresh();\n")
	if init < 0 {
		t.Fatal("indexHTML に初期化時の refresh(); がない")
	}
	if call > init {
		t.Fatal("applyStaticI18n(); が初期化時の refresh(); より後にある")
	}
	// 言語セレクタが現在言語を表示する処理が残っていること
	if !strings.Contains(indexHTML, "sel.value=LANG") {
		t.Fatal("言語セレクタへ現在言語を設定する処理がない")
	}
	if appVersion != "v1.0.40" {
		t.Fatalf("appVersion = %q", appVersion)
	}
}

// JSの関数が定義だけで未参照になっていないこと（同種の未呼び出し監査）。
// onclick属性・setInterval・onclick代入での参照も「参照」として数える。
func TestNoUnreferencedJSFunctions(t *testing.T) {
	defRe := regexp.MustCompile(`(?:async\s+)?function\s+([A-Za-z_$][\w$]*)\s*\(`)
	for _, m := range defRe.FindAllStringSubmatch(indexHTML, -1) {
		name := m[1]
		if strings.Count(indexHTML, name) < 2 {
			t.Errorf("JS関数 %s が定義だけで未参照", name)
		}
	}
}

// 静的UIのテキストと placeholder がすべて辞書にあること。
// 言語名・Check Update・折りたたみ記号など全言語共通のものは除く。
func TestStaticUIStringsInDict(t *testing.T) {
	body := indexHTML
	if i := strings.Index(body, "<body>"); i >= 0 {
		body = body[i:]
	}
	if i := strings.Index(body, "<script>"); i >= 0 {
		body = body[:i]
	}
	skip := map[string]bool{
		"言語 / Language:": true, "日本語": true, "English": true,
		"繁體中文": true, "简体中文": true, "Check Update": true, "▼": true,
		"__VERSION__": true,
	}
	textRe := regexp.MustCompile(`>([^<]+)<`)
	for _, m := range textRe.FindAllStringSubmatch(body, -1) {
		s := strings.TrimSpace(m[1])
		if s == "" || skip[s] {
			continue
		}
		if _, ok := i18nDict[s]; !ok {
			t.Errorf("静的UI文字列が辞書にない: %q", s)
		}
	}
	phRe := regexp.MustCompile(`placeholder="([^"]*)"`)
	for _, m := range phRe.FindAllStringSubmatch(body, -1) {
		if _, ok := i18nDict[m[1]]; !ok {
			t.Errorf("placeholder が辞書にない: %q", m[1])
		}
	}
}

// JSの t('...') と Goの tr("...") のキーがすべて辞書にあること
// （辞書未適用・キーずれの監査）。テストファイルと辞書自体は除く。
func TestI18nKeysInDict(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	tRe := regexp.MustCompile(`\bt\('((?:[^'\\]|\\.)*)'\)`)
	trRe := regexp.MustCompile(`\btr\("((?:[^"\\]|\\.)*)"\)`)
	unescape := func(s string) string {
		s = strings.ReplaceAll(s, `\'`, "'")
		s = strings.ReplaceAll(s, `\"`, `"`)
		s = strings.ReplaceAll(s, `\n`, "\n")
		return s
	}
	checked := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "i18n_dict.go" {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, re := range []*regexp.Regexp{tRe, trRe} {
			for _, m := range re.FindAllStringSubmatch(string(data), -1) {
				key := unescape(m[1])
				checked++
				if _, ok := i18nDict[key]; !ok {
					t.Errorf("%s: 辞書にないキー %q", f, key)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("t()/tr() キーが1件も検査されていない")
	}
}

// バックアップ管理の「操作」列（ファイル名由来）が選択言語で表示されること。
// v1.0.33 までは辞書に訳があるのに未適用で日本語のままだった。
func TestBackupOpLabelTranslated(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LOCALAPPDATA", dir)
	defer setLang(langJA)
	day := filepath.Join(dir, "backups", "2026-12-26")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	name := "GUNDAMBREAKER4_20261226_150000_設計図書き戻し.sav"
	if err := os.WriteFile(filepath.Join(day, name), []byte("dummy"), 0o644); err != nil {
		t.Fatal(err)
	}
	for lang, want := range map[string]string{
		langJA:     "設計図書き戻し",
		langEN:     "Write Back Blueprint",
		langZHHant: "寫回設計圖",
	} {
		if err := setLang(lang); err != nil {
			t.Fatal(err)
		}
		items := listBackups(dir, "")
		if len(items) != 1 {
			t.Fatalf("%s: backups = %d件", lang, len(items))
		}
		if items[0].Op != want {
			t.Errorf("%s: Op = %q, want %q", lang, items[0].Op, want)
		}
	}
}
