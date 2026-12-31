package main

// v1.0.37: 「現在の機体をライブラリに保存」とシェア機能の一時停止。
// UI無効化＋サーバー側エンドポイント拒否＋4言語文言を検証する。

import (
	"os"
	"strings"
	"testing"
)

func TestV1037SuspendedMessagesI18n(t *testing.T) {
	keys := []string{currentSaveSuspendedMsg, shareSuspendedMsg, "シェア機能は一時停止中です"}
	for _, k := range keys {
		tr, ok := i18nDict[k]
		if !ok {
			t.Fatalf("辞書にない: %q", k)
		}
		for i, v := range tr {
			if v == "" || v == k {
				t.Fatalf("翻訳が空/原文のまま: %q [%d]", k, i)
			}
		}
	}
	defer setLang(langJA)
	seen := map[string]bool{}
	for _, lang := range []string{langJA, langEN, langZHHant, langZHHans} {
		if err := setLang(lang); err != nil {
			t.Fatal(err)
		}
		for _, msg := range []string{currentSaveSuspendedMsg, shareSuspendedMsg} {
			got := suspendedError(msg).Error()
			if got == "" {
				t.Fatalf("%s: 停止エラーが空", lang)
			}
			if lang != langJA && got == msg {
				t.Fatalf("%s: 停止エラーが日本語のまま", lang)
			}
			seen[lang+":"+got] = true
		}
	}
	if len(seen) != 8 {
		t.Fatalf("4言語×2文言が区別できない: %d", len(seen))
	}
}

func TestV1037SuspendedUIAndEndpoints(t *testing.T) {
	// UI: 現在の機体の保存・シェア、セーブ/ライブラリのシェア、
	// シェア取り込みボタンが無効化され理由が付くこと。
	for _, frag := range []string{
		`id="shareImportOpen" disabled`,
		"sb.disabled=true",
		"shb.disabled=true",
		currentSaveSuspendedMsg,
		shareSuspendedMsg,
		"シェア機能は一時停止中です",
	} {
		if !strings.Contains(indexHTML, frag) {
			t.Fatalf("UI配線が無い: %s", frag)
		}
	}
	if strings.Count(indexHTML, "shb.disabled=true") != 3 {
		t.Fatalf("シェアボタン無効化が3箇所（現在の機体/セーブ/ライブラリ）でない: %d",
			strings.Count(indexHTML, "shb.disabled=true"))
	}
	// サーバー側: 3エンドポイントとも停止エラーを返し、
	// 保存・生成・取り込みの関数を呼ばないこと。
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)
	for _, ep := range []string{"/api/current-save", "/api/share-export", "/api/share-import"} {
		i := strings.Index(body, `mux.HandleFunc("`+ep+`"`)
		if i < 0 {
			t.Fatalf("エンドポイントが無い: %s", ep)
		}
		seg := body[i:]
		if j := strings.Index(seg, "\n\t})\n"); j >= 0 {
			seg = seg[:j]
		}
		if !strings.Contains(seg, "suspendedError(") {
			t.Fatalf("%s が停止エラーを返していない", ep)
		}
		for _, call := range []string{"saveCurrentMachine(", "shareExportCurrent(", "shareExportSave(", ".shareExport(", ".shareImport("} {
			if strings.Contains(seg, call) {
				t.Fatalf("%s が停止中なのに %s を呼んでいる", ep, call)
			}
		}
	}
	if appVersion != "v1.0.38" {
		t.Fatalf("appVersion = %q", appVersion)
	}
}
