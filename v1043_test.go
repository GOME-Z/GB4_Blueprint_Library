package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
)

// アイテムパック受領フラグ5件の除去（v1.0.43）。
// 開始できないSteam由来セーブで5件検出→除去→件数199→194、
// 検証セーブBとバイト一致、他バイト不変を確認する。
func TestRemoveDLCItemPackFlags(t *testing.T) {
	src := os.ExpandEnv("$HOME/workspace/user/files/GUNDAMBREAKER4_from_steam_cannot_start.sav")
	data, err := os.ReadFile(src)
	if err != nil {
		t.Skipf("サンプルなし: %v", err)
	}
	present, err := dlcItemPackFlagsPresent(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(present) != 5 {
		t.Fatalf("検出=%v want 5件", present)
	}
	_, before, err := locateGameFlagMap(data)
	if err != nil {
		t.Fatal(err)
	}
	out, removed, err := removeDLCItemPackFlags(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 5 {
		t.Fatalf("除去=%v want 5件", removed)
	}
	_, after, err := locateGameFlagMap(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 199 || len(after) != 194 {
		t.Fatalf("件数 %d→%d want 199→194", len(before), len(after))
	}
	// 対象フラグ文字列が残っていないこと。
	for _, name := range dlcItemPackFlags {
		if bytes.Contains(out, []byte(name)) {
			t.Fatalf("%s が残存", name)
		}
	}
	// 実機開始確認済みの検証セーブBとバイト一致すること。
	testB := os.ExpandEnv("$HOME/workspace/proactivity/gb4-dlc-flag-test/GUNDAMBREAKER4_testB_no5flags.sav")
	if want, err := os.ReadFile(testB); err == nil {
		if !bytes.Equal(out, want) {
			t.Fatal("検証セーブBと一致しない")
		}
	}
	// 除去後のセーブでは対象なし（再除去は no-op）。
	present, err = dlcItemPackFlagsPresent(out)
	if err != nil || len(present) != 0 {
		t.Fatalf("除去後の検出=%v err=%v", present, err)
	}
	out2, removed2, err := removeDLCItemPackFlags(out)
	if err != nil || out2 != nil || len(removed2) != 0 {
		t.Fatalf("再除去が no-op でない: removed=%v err=%v", removed2, err)
	}
	// 設計図セクションが除去後も読めること。
	if _, err := locateSection(out); err != nil {
		t.Fatalf("除去後に設計図が読めない: %v", err)
	}
}

// 対象フラグが無いセーブ（PS5由来、開始できる側）では何もしない。
func TestRemoveDLCItemPackFlagsNone(t *testing.T) {
	src := os.ExpandEnv("$HOME/workspace/user/files/GUNDAMBREAKER4_from_ps5_can_start_0_yjjg.sav")
	data, err := os.ReadFile(src)
	if err != nil {
		t.Skipf("サンプルなし: %v", err)
	}
	present, err := dlcItemPackFlagsPresent(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(present) != 0 {
		t.Fatalf("検出=%v want 0件", present)
	}
	out, removed, err := removeDLCItemPackFlags(data)
	if err != nil || out != nil || len(removed) != 0 {
		t.Fatalf("no-op でない: removed=%v err=%v", removed, err)
	}
}

// UI: フラグ除去ボックスは詳細表示ON時のみ表示されること。
func TestDLCFlagBoxDetailOnly(t *testing.T) {
	for _, want := range []string{
		"#dlcFlagBox{display:none;",
		"body.detailOn #dlcFlagBox{display:block}",
		`id="dlcFlagBox"`,
		`id="dlcFlagRemoveBtn"`,
		"/api/dlc-flags",
		"/api/dlc-flags-remove",
	} {
		if !strings.Contains(indexHTML, want) {
			t.Fatalf("indexHTML に %q がない", want)
		}
	}
}

// API: 状態取得→除去（バックアップ作成）→再取得で0件。
func TestDLCFlagHandlers(t *testing.T) {
	src := os.ExpandEnv("$HOME/workspace/user/files/GUNDAMBREAKER4_from_steam_cannot_start.sav")
	data, err := os.ReadFile(src)
	if err != nil {
		t.Skipf("サンプルなし: %v", err)
	}
	dir := t.TempDir()
	savePath := dir + "/GUNDAMBREAKER4.sav"
	if err := os.WriteFile(savePath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	registerDLCFlagHandlers(mux, Library{Folder: dir + "/library"})
	call := func(path string) map[string]any {
		body := strings.NewReader(`{"savePath":` + strconv.Quote(savePath) + `}`)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("POST", path, body))
		var d map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
			t.Fatalf("%s: %v (%s)", path, err, rec.Body.String())
		}
		return d
	}
	d := call("/api/dlc-flags")
	if got := len(d["present"].([]any)); got != 5 {
		t.Fatalf("present=%d want 5 (%v)", got, d)
	}
	d = call("/api/dlc-flags-remove")
	if d["ok"] != true || len(d["removed"].([]any)) != 5 {
		t.Fatalf("remove結果異常: %v", d)
	}
	if _, err := os.Stat(d["backup"].(string)); err != nil {
		t.Fatalf("バックアップなし: %v", err)
	}
	d = call("/api/dlc-flags")
	if got := len(d["present"].([]any)); got != 0 {
		t.Fatalf("除去後present=%d want 0", got)
	}
	// 2回目の除去はエラー（対象なし）。
	d = call("/api/dlc-flags-remove")
	if d["error"] == nil {
		t.Fatalf("2回目除去がエラーにならない: %v", d)
	}
}
