package main

// v1.0.37一時停止＋v1.0.39シェア復帰: 現在の機体の保存・シェアのみ停止。
// UI無効化＋サーバー側エンドポイント拒否＋4言語文言を検証する。

import (
	"os"
	"strings"
	"testing"
)

func TestV1037SuspendedMessagesI18n(t *testing.T) {
	keys := []string{currentSaveSuspendedMsg, currentShareSuspendedMsg}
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
		for _, msg := range []string{currentSaveSuspendedMsg, currentShareSuspendedMsg} {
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
	// UI: 現在の機体の保存・シェアのみ無効化され理由が付くこと。
	// セーブ/ライブラリのシェアとシェア取り込みは復帰（無効化なし）。
	for _, frag := range []string{
		`id="shareImportOpen" onclick="showShareImport()"`,
		"sb.disabled=true",
		"shb.disabled=true",
		currentSaveSuspendedMsg,
		currentShareSuspendedMsg,
	} {
		if !strings.Contains(indexHTML, frag) {
			t.Fatalf("UI配線が無い: %s", frag)
		}
	}
	if strings.Count(indexHTML, "shb.disabled=true") != 1 {
		t.Fatalf("シェアボタン無効化が1箇所（現在の機体のみ）でない: %d",
			strings.Count(indexHTML, "shb.disabled=true"))
	}
	// サーバー側: current-save は停止、share-export は現在の機体のみ
	// 停止でセーブ/ライブラリは生成、share-import は取り込み実行。
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)
	segOf := func(ep string) string {
		i := strings.Index(body, `mux.HandleFunc("`+ep+`"`)
		if i < 0 {
			t.Fatalf("エンドポイントが無い: %s", ep)
		}
		seg := body[i:]
		if j := strings.Index(seg, "\n\t})\n"); j >= 0 {
			seg = seg[:j]
		}
		return seg
	}
	if seg := segOf("/api/current-save"); !strings.Contains(seg, "suspendedError(currentSaveSuspendedMsg)") ||
		strings.Contains(seg, "saveCurrentMachine(") {
		t.Fatal("current-save が停止状態でない")
	}
	seg := segOf("/api/share-export")
	if !strings.Contains(seg, "suspendedError(currentShareSuspendedMsg)") ||
		!strings.Contains(seg, "shareExportSave(") || !strings.Contains(seg, ".shareExport(") ||
		strings.Contains(seg, "shareExportCurrent(") {
		t.Fatal("share-export の復帰範囲が想定と違う")
	}
	if seg := segOf("/api/share-import"); !strings.Contains(seg, ".shareImport(") {
		t.Fatal("share-import が復帰していない")
	}
	if appVersion != "v1.0.43" {
		t.Fatalf("appVersion = %q", appVersion)
	}
}
