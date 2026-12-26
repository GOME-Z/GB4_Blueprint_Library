package main

// v1.0.25: GitHub Check Update。
// v1.0.33: リポジトリ公開に伴い、認証なしで公開Releases APIを叩く方式に
// 変更した。認証情報の設定・保存・送信は行わない。
// 未認証アクセスにはGitHub側のレート制限があるため、制限時はその旨を
// 選択言語で表示する。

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
	req.Header.Set("User-Agent", "GB4_Blueprint_Library/"+appVersion)
	client := &http.Client{Timeout: 60 * time.Second}
	return client.Do(req)
}

// githubAPIError はGitHub APIのエラー応答を選択言語の文言にする。
// 未認証アクセスのレート制限（403/429、残回数0、または応答文中の
// "rate limit"）は、時間をおいて再試行するよう案内する。
func githubAPIError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	rateLimited := resp.StatusCode == 429 ||
		resp.Header.Get("X-RateLimit-Remaining") == "0" ||
		strings.Contains(strings.ToLower(string(body)), "rate limit")
	if rateLimited && (resp.StatusCode == 403 || resp.StatusCode == 429) {
		return fmt.Errorf(tr("GitHub APIのレート制限に達しました。しばらく待ってから再度お試しください（%d）"), resp.StatusCode)
	}
	if resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404 {
		return fmt.Errorf(tr("GitHubにアクセスできませんでした（%d）。ネットワーク接続を確認してください"), resp.StatusCode)
	}
	return fmt.Errorf(tr("GitHub APIエラー: %d"), resp.StatusCode)
}

func fetchLatestRelease() (*ghRelease, error) {
	resp, err := ghRequest("GET", "https://api.github.com/repos/"+updateRepo+"/releases/latest", "application/vnd.github+json")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, githubAPIError(resp)
	}
	var rel ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

func registerUpdateHandlers(mux *http.ServeMux) {
	mux.HandleFunc("/api/check-update", func(w http.ResponseWriter, r *http.Request) {
		rel, err := fetchLatestRelease()
		if err != nil {
			logErrorf("Check Update失敗 err=%v", err)
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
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
			"ok": true, "current": appVersion,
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
			err := githubAPIError(resp)
			logErrorf("更新ダウンロード失敗 asset=%s err=%v", req.AssetName, err)
			json.NewEncoder(w).Encode(map[string]any{"error": fmt.Sprintf(tr("ダウンロードに失敗しました: %s"), err.Error())})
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
