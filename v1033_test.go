package main

// v1.0.33: 認証情報の廃止に伴う移行と、未認証Check Updateのエラー文言。
// 実物の認証情報は使わない（ダミー文字列のみ）。

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 旧 config.json に認証情報の項目が残っていれば、読み込み時に
// ファイルから削除され、他の項目は保持されること。
func TestConfigMigrationRemovesLegacyCredential(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LOCALAPPDATA", dir)
	cfgDir := filepath.Join(dir, "GB4_Blueprint_Library")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "config.json")
	legacy := `{
  "csvFolder": "C:\\dummy\\part_names.csv",
  "backupRetentionDays": 7,
  "githubToken": "dummy-legacy-value",
  "language": "en",
  "unknownFutureField": true
}
`
	if err := os.WriteFile(cfgPath, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	c := loadAppConfig()
	if c.Language != "en" || c.CSVFolder == "" ||
		c.BackupRetentionDays == nil || *c.BackupRetentionDays != 7 {
		t.Fatalf("他の項目が保持されていない: %+v", c)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "githubToken") ||
		strings.Contains(string(data), "dummy-legacy-value") {
		t.Fatalf("旧項目がファイルに残っている: %s", data)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("移行後のconfigがJSONでない: %v", err)
	}
	if _, ok := raw["unknownFutureField"]; !ok {
		t.Fatal("未知の項目まで消えている")
	}
	// 2回目の読み込みでも壊れない
	if got := loadAppConfig().Language; got != "en" {
		t.Fatalf("再読込 language=%q", got)
	}
}

// レート制限（403 + 残回数0 / 429 / 応答文中の rate limit）は
// 選択言語で「待って再試行」の文言になること。その他の403/404は
// ネットワーク確認の文言になること。
func TestGitHubAPIErrorWording(t *testing.T) {
	defer setLang(langJA)
	cases := []struct {
		lang   string
		resp   *http.Response
		body   string
		expect string
	}{
		{langJA, &http.Response{StatusCode: 403, Header: http.Header{"X-Ratelimit-Remaining": {"0"}}}, "", "レート制限"},
		{langEN, &http.Response{StatusCode: 429, Header: http.Header{}}, "", "rate limit"},
		{langZHHant, &http.Response{StatusCode: 403, Header: http.Header{}}, `{"message":"API rate limit exceeded"}`, "速率限制"},
		{langJA, &http.Response{StatusCode: 404, Header: http.Header{}}, "", "ネットワーク接続を確認"},
		{langEN, &http.Response{StatusCode: 404, Header: http.Header{}}, "", "network connection"},
		{langZHHant, &http.Response{StatusCode: 500, Header: http.Header{}}, "", "GitHub API錯誤: 500"},
	}
	for _, tc := range cases {
		setLang(tc.lang)
		tc.resp.Body = io.NopCloser(strings.NewReader(tc.body))
		err := githubAPIError(tc.resp)
		if err == nil || !strings.Contains(err.Error(), tc.expect) {
			t.Errorf("lang=%s status=%d err=%v, want containing %q",
				tc.lang, tc.resp.StatusCode, err, tc.expect)
		}
	}
}
