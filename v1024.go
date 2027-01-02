package main

// v1.0.24: セーブバックアップのフォルダ分け・保持期間・管理画面。
//
// - 新しいバックアップはライブラリフォルダ内の backups/YYYY-MM-DD/ に
//   GUNDAMBREAKER4_YYYYMMDD_HHMMSS_<操作>.sav として保存する。
// - 旧バージョンがセーブファイルの隣に作った
//   GUNDAMBREAKER4.sav.bak_* / .backup_* も一覧に表示し、
//   復元・個別削除ができる（自動削除の対象にはしない）。
// - 保持期間（1日／7日／14日／28日／削除しない）は config.json に保存。
//   期限切れの自動削除は backups フォルダ内の、ツールが作った
//   バックアップファイルだけに限定する。セーブ本体・ライブラリの
//   設計図／ジオラマ・旧形式バックアップは自動削除しない。
// - 復元はゲーム起動中／セーブ使用中はブロックし、復元前に
//   現在のセーブのバックアップを必ず作る。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ---- 設定（config.json。CSVフォルダ設定と共存させる） ----

type appConfig struct {
	CSVFolder           string   `json:"csvFolder"`
	BackupRetentionDays *int     `json:"backupRetentionDays,omitempty"`
	Language            string   `json:"language,omitempty"`
	SortMode            string   `json:"sortMode,omitempty"`
	SortDesc            bool     `json:"sortDesc,omitempty"`
	ManualOrder         []string `json:"manualOrder,omitempty"`
}

// configLoadMu は設定読込と旧設定の移行（下記）を直列化する。
var configLoadMu sync.Mutex

func loadAppConfig() appConfig {
	configLoadMu.Lock()
	defer configLoadMu.Unlock()
	var c appConfig
	data, err := os.ReadFile(configPath())
	if err != nil {
		return c
	}
	json.Unmarshal(data, &c)
	// v1.0.33 移行: 旧バージョンが保存した認証情報の項目が残っていれば、
	// 読み込み時にファイルから削除する（他の項目はそのまま保持する）。
	// 値自体はログにも画面にも出さない。
	var raw map[string]json.RawMessage
	if json.Unmarshal(data, &raw) == nil {
		if _, ok := raw["githubToken"]; ok {
			delete(raw, "githubToken")
			if out, err := json.MarshalIndent(raw, "", "  "); err == nil {
				os.WriteFile(configPath(), append(out, '\n'), 0o644)
			}
		}
	}
	return c
}

func saveAppConfig(c appConfig) error {
	data, _ := json.MarshalIndent(c, "", "  ")
	os.MkdirAll(filepath.Dir(configPath()), 0o755)
	return os.WriteFile(configPath(), data, 0o644)
}

// backupRetentionDays は保持日数を返す。0 は「削除しない」。
// 未設定の場合も安全側に倒して「削除しない」。
func backupRetentionDays() int {
	c := loadAppConfig()
	if c.BackupRetentionDays == nil {
		return 0
	}
	switch *c.BackupRetentionDays {
	case 1, 7, 14, 28:
		return *c.BackupRetentionDays
	}
	return 0
}

// ---- バックアップの作成・一覧・整理 ----

func backupRoot(libFolder string) string {
	return filepath.Join(libFolder, "backups")
}

// createSaveBackup はセーブデータのコピーを backups/YYYY-MM-DD/ に保存し、
// そのパスを返す。保存後に保持期間を過ぎた古いバックアップを整理する。
func createSaveBackup(libFolder string, data []byte, op string) (string, error) {
	now := time.Now()
	dir := filepath.Join(backupRoot(libFolder), now.Format("2006-01-02"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	base := fmt.Sprintf("GUNDAMBREAKER4_%s_%s", now.Format("20060102_150405"), op)
	path := filepath.Join(dir, base+".sav")
	for i := 2; ; i++ {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			break
		}
		path = filepath.Join(dir, fmt.Sprintf("%s_%d.sav", base, i))
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	cleanupOldBackups(libFolder)
	return path, nil
}

// cleanupOldBackups は保持期間を過ぎたバックアップを削除する。
// 対象は backups フォルダ内の GUNDAMBREAKER4_*.sav だけ。
func cleanupOldBackups(libFolder string) int {
	days := backupRetentionDays()
	if days <= 0 {
		return 0
	}
	cutoff := time.Now().AddDate(0, 0, -days)
	root := backupRoot(libFolder)
	removed := 0
	filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		name := info.Name()
		if strings.HasPrefix(name, "GUNDAMBREAKER4_") && strings.HasSuffix(name, ".sav") && info.ModTime().Before(cutoff) {
			if os.Remove(path) == nil {
				removed++
			}
		}
		return nil
	})
	// 空になった日付フォルダを片付ける（backups 自体は残す）
	if dirs, err := os.ReadDir(root); err == nil {
		for _, d := range dirs {
			if d.IsDir() {
				os.Remove(filepath.Join(root, d.Name())) // 空でなければ失敗して残る
			}
		}
	}
	return removed
}

type backupItem struct {
	ID     string `json:"id"`   // 復元・削除で使う識別子
	Name   string `json:"name"` // ファイル名
	Date   string `json:"date"` // 表示用日時
	Size   int64  `json:"size"`
	Op     string `json:"op"`     // 元の操作（分かれば）
	Legacy bool   `json:"legacy"` // 旧形式（セーブの隣）
	Path   string `json:"path"`
	mtime  time.Time
}

// backupOpLabel はファイル名から元の操作を取り出す。
func backupOpLabel(name string) string {
	// GUNDAMBREAKER4_20261223_171000_設計図書き戻し.sav
	s := strings.TrimSuffix(name, ".sav")
	parts := strings.Split(s, "_")
	if len(parts) >= 4 {
		return strings.Join(parts[3:], "_")
	}
	return ""
}

func listBackups(libFolder, savePath string) []backupItem {
	out := []backupItem{}
	root := backupRoot(libFolder)
	filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		name := info.Name()
		if !strings.HasPrefix(name, "GUNDAMBREAKER4_") || !strings.HasSuffix(name, ".sav") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		out = append(out, backupItem{
			ID: rel, Name: name, Date: info.ModTime().Format("2006/01/02 15:04:05"),
			Size: info.Size(), Op: tr(backupOpLabel(name)), Path: path, mtime: info.ModTime(),
		})
		return nil
	})
	// 旧形式: セーブファイルの隣の .bak_* / .backup_*
	if savePath != "" {
		for _, pat := range []string{savePath + ".bak_*", savePath + ".backup_*"} {
			files, _ := filepath.Glob(pat)
			for _, f := range files {
				info, err := os.Stat(f)
				if err != nil || info.IsDir() {
					continue
				}
				out = append(out, backupItem{
					ID: "legacy:" + filepath.Base(f), Name: filepath.Base(f),
					Date: info.ModTime().Format("2006/01/02 15:04:05"),
					Size: info.Size(), Op: tr("旧形式（セーブと同じフォルダ）"),
					Legacy: true, Path: f, mtime: info.ModTime(),
				})
			}
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].mtime.After(out[b].mtime) })
	return out
}

// resolveBackupID は識別子を実パスに変換する。backups フォルダ内か、
// 旧形式パターンに一致するセーブ隣のファイルだけを許可する。
func resolveBackupID(libFolder, savePath, id string) (string, bool) {
	if strings.HasPrefix(id, "legacy:") {
		name := strings.TrimPrefix(id, "legacy:")
		base := filepath.Base(savePath)
		if savePath == "" || filepath.Base(name) != name ||
			!(strings.HasPrefix(name, base+".bak_") || strings.HasPrefix(name, base+".backup_")) {
			return "", false
		}
		return filepath.Join(filepath.Dir(savePath), name), true
	}
	root := backupRoot(libFolder)
	path := filepath.Join(root, filepath.Clean(id))
	rel, err := filepath.Rel(root, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", false
	}
	name := filepath.Base(path)
	if !strings.HasPrefix(name, "GUNDAMBREAKER4_") || !strings.HasSuffix(name, ".sav") {
		return "", false
	}
	return path, true
}

// ---- バックアップ管理画面のAPI ----

func registerBackupHandlers(mux *http.ServeMux, lib Library) {
	mux.HandleFunc("/api/backups", func(w http.ResponseWriter, r *http.Request) {
		items := listBackups(lib.Folder, defaultSavePath())
		json.NewEncoder(w).Encode(map[string]any{
			"backups": items, "retentionDays": backupRetentionDays(),
			"backupFolder": backupRoot(lib.Folder),
		})
	})
	mux.HandleFunc("/api/backup-retention", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Days int }
		json.NewDecoder(r.Body).Decode(&req)
		switch req.Days {
		case 0, 1, 7, 14, 28:
		default:
			json.NewEncoder(w).Encode(map[string]any{"error": tr("保持期間は 1日／7日／14日／28日／削除しない から選んでください")})
			return
		}
		c := loadAppConfig()
		days := req.Days
		c.BackupRetentionDays = &days
		if err := saveAppConfig(c); err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		removed := cleanupOldBackups(lib.Folder)
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "retentionDays": req.Days, "removed": removed})
	})
	mux.HandleFunc("/api/backup-delete", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ ID string }
		json.NewDecoder(r.Body).Decode(&req)
		path, ok := resolveBackupID(lib.Folder, defaultSavePath(), req.ID)
		if !ok {
			json.NewEncoder(w).Encode(map[string]any{"error": tr("バックアップが見つかりませんでした")})
			return
		}
		if err := os.Remove(path); err != nil {
			logErrorf("バックアップ削除失敗 path=%s err=%v", path, err)
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		logInfof("バックアップ削除完了 file=%s", filepath.Base(path))
		json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	mux.HandleFunc("/api/backup-restore", func(w http.ResponseWriter, r *http.Request) {
		savePath := defaultSavePath()
		if guardSaveWrite(w, savePath) {
			return
		}
		saveWriteMu.Lock()
		defer saveWriteMu.Unlock()
		var req struct{ ID string }
		json.NewDecoder(r.Body).Decode(&req)
		path, ok := resolveBackupID(lib.Folder, savePath, req.ID)
		if !ok {
			json.NewEncoder(w).Encode(map[string]any{"error": tr("バックアップが見つかりませんでした")})
			return
		}
		data, err := os.ReadFile(path)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		if _, diag, err := locateSectionDiag(data); err != nil {
			logErrorf("バックアップ復元: 復元元が読めません file=%s %s err=%v", filepath.Base(path), diag, err)
			json.NewEncoder(w).Encode(map[string]any{"error": tr("このファイルはセーブデータとして読み取れません: ") + err.Error()})
			return
		}
		logInfof("バックアップ復元開始 file=%s", filepath.Base(path))
		// 復元前に現在のセーブをバックアップする
		cur, err := os.ReadFile(savePath)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		backup, err := createSaveBackup(lib.Folder, cur, "復元前")
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": tr("復元前バックアップに失敗しました: ") + err.Error()})
			return
		}
		if err := writeFileAtomic(savePath, data); err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error(), "backup": backup})
			return
		}
		// 書き戻したセーブが再パースできるか確認
		if written, err := os.ReadFile(savePath); err == nil {
			if _, err := locateSection(written); err != nil {
				json.NewEncoder(w).Encode(map[string]any{"error": tr("復元後の検証に失敗しました: ") + err.Error(), "backup": backup})
				return
			}
		}
		logInfof("バックアップ復元完了 file=%s 復元前バックアップ=%s", filepath.Base(path), filepath.Base(backup))
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "backup": backup})
	})
}
