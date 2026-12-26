package main

// v1.0.25: GitHub Check Update（プライベートリポジトリ対応）。
// 利用者が自分のGitHubトークンを設定し、Releases APIで最新版を確認する。
// トークンは config.json にローカル保存し、送信先は api.github.com のみ。
// ダウンロードはEXEと同じフォルダへ保存するだけで、自動置き換えはしない。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const updateRepo = "GOME-Z/GB4_Blueprint_Library"

func githubToken() string { return loadAppConfig().GitHubToken }

func parseVersion(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	parts := strings.Split(v, ".")
	out := make([]int, len(parts))
	for i, p := range parts {
		n, _ := strconv.Atoi(p)
		out[i] = n
	}
	return out
}

func versionNewer(latest, current string) bool {
	a, b := parseVersion(latest), parseVersion(current)
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return x > y
		}
	}
	return false
}

type ghRelease struct {
	TagName string `json:"tag_name"`
	Name    string `json:"name"`
	HTMLURL string `json:"html_url"`
	Assets  []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Size int64  `json:"size"`
	} `json:"assets"`
}

func ghRequest(method, url, accept string) (*http.Response, error) {
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if t := githubToken(); t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
	client := &http.Client{Timeout: 60 * time.Second}
	return client.Do(req)
}

func fetchLatestRelease() (*ghRelease, error) {
	resp, err := ghRequest("GET", "https://api.github.com/repos/"+updateRepo+"/releases/latest", "application/vnd.github+json")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404 {
		return nil, fmt.Errorf(tr("GitHubにアクセスできませんでした（%d）。プライベートリポジトリのため、トークン設定を確認してください"), resp.StatusCode)
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf(tr("GitHub APIエラー: %d"), resp.StatusCode)
	}
	var rel ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

func registerUpdateHandlers(mux *http.ServeMux) {
	mux.HandleFunc("/api/update-token", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			var req struct{ Token string }
			json.NewDecoder(r.Body).Decode(&req)
			c := loadAppConfig()
			c.GitHubToken = strings.TrimSpace(req.Token)
			logInfof("GitHubトークン設定: 設定済み=%v（値自体は記録しません）", c.GitHubToken != "")
			if err := saveAppConfig(c); err != nil {
				json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
				return
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "hasToken": githubToken() != ""})
	})
	mux.HandleFunc("/api/check-update", func(w http.ResponseWriter, r *http.Request) {
		if githubToken() == "" {
			json.NewEncoder(w).Encode(map[string]any{"error": tr("トークンが未設定です。プライベートリポジトリのため、GitHubトークンを設定してください"), "hasToken": false})
			return
		}
		rel, err := fetchLatestRelease()
		if err != nil {
			logErrorf("Check Update失敗 err=%v", err)
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error(), "hasToken": true})
			return
		}
		logInfof("Check Update: 現在=%s 最新=%s 更新あり=%v", appVersion, rel.TagName, versionNewer(rel.TagName, appVersion))
		assetName := ""
		var assetID, assetSize int64
		// v1.0.28: 固定名EXEを最優先、次にバージョン付きEXE、なければzip。
		for _, a := range rel.Assets {
			if a.Name == fixedExeName {
				assetName, assetID, assetSize = a.Name, a.ID, a.Size
				break
			}
		}
		for _, ext := range []string{".exe", ".zip"} {
			if assetName != "" {
				break
			}
			for _, a := range rel.Assets {
				if strings.HasSuffix(strings.ToLower(a.Name), ext) && !strings.Contains(strings.ToLower(a.Name), "source") {
					assetName, assetID, assetSize = a.Name, a.ID, a.Size
					break
				}
			}
			if assetName != "" {
				break
			}
		}
		json.NewEncoder(w).Encode(map[string]any{
			"ok": true, "hasToken": true, "current": appVersion,
			"latest": rel.TagName, "updateAvailable": versionNewer(rel.TagName, appVersion),
			"assetName": assetName, "assetId": assetID, "assetSize": assetSize,
			"htmlUrl": rel.HTMLURL,
		})
	})
	mux.HandleFunc("/api/download-update", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			AssetID   int64
			AssetName string
		}
		json.NewDecoder(r.Body).Decode(&req)
		if req.AssetID == 0 || req.AssetName == "" || filepath.Base(req.AssetName) != req.AssetName {
			json.NewEncoder(w).Encode(map[string]any{"error": tr("ダウンロード対象が不正です")})
			return
		}
		logInfof("更新ダウンロード開始 asset=%s id=%d", req.AssetName, req.AssetID)
		resp, err := ghRequest("GET", fmt.Sprintf("https://api.github.com/repos/%s/releases/assets/%d", updateRepo, req.AssetID), "application/octet-stream")
		if err != nil {
			logErrorf("更新ダウンロード失敗 asset=%s err=%v", req.AssetName, err)
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			json.NewEncoder(w).Encode(map[string]any{"error": fmt.Sprintf(tr("ダウンロードに失敗しました: %d"), resp.StatusCode)})
			return
		}
		dir := "."
		if exe, err := os.Executable(); err == nil {
			dir = filepath.Dir(exe)
		}
		dest := filepath.Join(dir, req.AssetName)
		if isExeAsset(req.AssetName) {
			// v1.0.28: 一時ファイルへ落として、同じ名前・場所のEXEに上書き置き換え。
			dest = filepath.Join(dir, ".gb4_update_tmp.exe")
		}
		f, err := os.Create(dest)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		n, err := io.Copy(f, resp.Body)
		f.Close()
		if err != nil {
			os.Remove(dest)
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		if isExeAsset(req.AssetName) {
			exePath, err := replaceCurrentExe(dest)
			if err != nil {
				logErrorf("更新EXE置き換え失敗 err=%v", err)
				json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
				return
			}
			logInfof("更新EXE置き換え完了 path=%s size=%d", exePath, n)
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "path": exePath, "size": n, "replaced": true})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "path": dest, "size": n})
	})
	mux.HandleFunc("/api/restart-update", func(w http.ResponseWriter, r *http.Request) {
		if err := restartSelf(); err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
}
