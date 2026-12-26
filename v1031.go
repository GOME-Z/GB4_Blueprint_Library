package main

// v1.0.31: デバッグ用LOGファイル。
//
// - 保存先は %LOCALAPPDATA%\GB4_Blueprint_Library\logs\ 配下
//   （ライブラリ・config.json と同じ永続フォルダ。EXEを上書き更新
//   しても消えない）。LOCALAPPDATA が無い環境ではEXEと同じフォルダの
//   logs\。環境変数 GB4LIB_LOG_DIR で上書き可能（テスト用）。
// - 起動ごとに gb4lib_YYYYMMDD_HHMMSS.log を新規作成し、起動/終了・
//   バージョン・セーブパス・パース結果（件数・スロット番号）・
//   エラー詳細・主要操作の成否を記録する。
// - GitHubトークンと part_names.csv の中身は記録しない。万一混入しても
//   トークンらしい文字列はマスクする。
// - 肥大化対策: 1ファイル5MBで次ファイルへ切り替え、古いログは
//   新しい20件だけ残す。ログ書込に失敗してもツール本体は止めない。
// - UIの「ログフォルダを開く」「最新ログを表示」から参照でき、
//   最新ログはダウンロードしてそのまま送れる。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	logMaxFileBytes = 5 << 20 // 5MBで次ファイルへ
	logKeepFiles    = 20
)

var (
	logMu      sync.Mutex
	logFile    *os.File
	logPath    string
	logDirPath string
	logBytes   int64
	logSeq     int
)

// トークンらしい文字列のマスク（保険。そもそも記録しない設計）。
var logSecretRe = regexp.MustCompile(`(?i)(ghp_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|gho_[A-Za-z0-9]{20,}|Bearer\s+[A-Za-z0-9._\-]{16,})`)

func logDir() string {
	if d := os.Getenv("GB4LIB_LOG_DIR"); d != "" {
		return d
	}
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		return filepath.Join(la, "GB4_Blueprint_Library", "logs")
	}
	if exe, err := os.Executable(); err == nil {
		return filepath.Join(filepath.Dir(exe), "logs")
	}
	return "logs"
}

// initLog はログファイルを開く。失敗してもエラーにせず、
// ログ無しでツール本体を続行させる。
func initLog() {
	logMu.Lock()
	defer logMu.Unlock()
	logDirPath = logDir()
	if err := os.MkdirAll(logDirPath, 0o755); err != nil {
		return
	}
	openLogFileLocked()
	pruneOldLogsLocked()
}

func openLogFileLocked() {
	if logFile != nil {
		logFile.Close()
		logFile = nil
	}
	now := time.Now()
	for {
		name := fmt.Sprintf("gb4lib_%s.log", now.Format("20060102_150405"))
		if logSeq > 0 {
			name = fmt.Sprintf("gb4lib_%s_%d.log", now.Format("20060102_150405"), logSeq)
		}
		path := filepath.Join(logDirPath, name)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			logFile = f
			logPath = path
			logBytes = 0
			return
		}
		if !os.IsExist(err) {
			logPath = ""
			return
		}
		logSeq++
		if logSeq > 100 {
			logPath = ""
			return
		}
	}
}

// pruneOldLogsLocked は古いログを新しい logKeepFiles 件だけ残す。
// 現在開いているファイルは削除しない。
func pruneOldLogsLocked() {
	entries, err := os.ReadDir(logDirPath)
	if err != nil {
		return
	}
	type item struct {
		path  string
		mtime time.Time
	}
	var items []item
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "gb4lib_") || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		p := filepath.Join(logDirPath, e.Name())
		if p == logPath {
			continue
		}
		if info, err := e.Info(); err == nil {
			items = append(items, item{p, info.ModTime()})
		}
	}
	sort.Slice(items, func(a, b int) bool { return items[a].mtime.After(items[b].mtime) })
	keep := logKeepFiles - 1 // 現在のファイル分を引く
	if keep < 0 {
		keep = 0
	}
	for i, it := range items {
		if i >= keep {
			os.Remove(it.path)
		}
	}
}

func writeLog(level, msg string) {
	msg = logSecretRe.ReplaceAllString(msg, tr("[マスク済み]"))
	line := fmt.Sprintf("%s [%s] %s\n", time.Now().Format("2006-01-02 15:04:05.000"), level, msg)
	logMu.Lock()
	defer logMu.Unlock()
	if logFile == nil {
		// initLog 前・失敗時は何もしない（本体を止めない）
		return
	}
	if logBytes+int64(len(line)) > logMaxFileBytes {
		logSeq++
		openLogFileLocked()
		pruneOldLogsLocked()
		if logFile == nil {
			return
		}
	}
	n, err := logFile.WriteString(line)
	if err != nil {
		return
	}
	logBytes += int64(n)
	logFile.Sync()
}

func logInfof(format string, args ...any)  { writeLog("INFO", fmt.Sprintf(format, args...)) }
func logErrorf(format string, args ...any) { writeLog("ERROR", fmt.Sprintf(format, args...)) }

func currentLogPath() string {
	logMu.Lock()
	defer logMu.Unlock()
	return logPath
}

func currentLogDir() string {
	logMu.Lock()
	defer logMu.Unlock()
	if logDirPath != "" {
		return logDirPath
	}
	return logDir()
}

// latestLogFile は最新のログファイルパスを返す（現在のファイル優先）。
func latestLogFile() string {
	if p := currentLogPath(); p != "" {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	dir := currentLogDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	best := ""
	var bestTime time.Time
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "gb4lib_") || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		if info, err := e.Info(); err == nil && (best == "" || info.ModTime().After(bestTime)) {
			best = filepath.Join(dir, e.Name())
			bestTime = info.ModTime()
		}
	}
	return best
}

// logTail はログ末尾 lines 行を返す。
func logTail(path string, lines int) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	// 大きいファイルでも末尾だけ読む
	const maxRead = 256 << 10
	if len(data) > maxRead {
		data = data[len(data)-maxRead:]
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	parts := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(parts) > lines {
		parts = parts[len(parts)-lines:]
	}
	return strings.Join(parts, "\n")
}

func registerLogHandlers(mux *http.ServeMux) {
	mux.HandleFunc("/api/log-info", func(w http.ResponseWriter, r *http.Request) {
		latest := latestLogFile()
		json.NewEncoder(w).Encode(map[string]any{
			"ok": true, "logDir": currentLogDir(), "currentLog": currentLogPath(),
			"latestLog": latest, "tail": logTail(latest, 200),
		})
	})
	mux.HandleFunc("/api/open-log-folder", func(w http.ResponseWriter, r *http.Request) {
		dir := currentLogDir()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error(), "logDir": dir})
			return
		}
		var cmd *exec.Cmd
		switch runtime.GOOS {
		case "windows":
			cmd = exec.Command("explorer", dir)
		case "darwin":
			cmd = exec.Command("open", dir)
		default:
			cmd = exec.Command("xdg-open", dir)
		}
		if err := cmd.Start(); err != nil {
			logErrorf("ログフォルダを開けませんでした dir=%s err=%v", dir, err)
			json.NewEncoder(w).Encode(map[string]any{"error": tr("フォルダを開けませんでした: ") + err.Error(), "logDir": dir})
			return
		}
		logInfof("ログフォルダを開きました dir=%s", dir)
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "logDir": dir})
	})
	mux.HandleFunc("/api/log-download", func(w http.ResponseWriter, r *http.Request) {
		latest := latestLogFile()
		if latest == "" {
			http.Error(w, tr("ログファイルがありません"), http.StatusNotFound)
			return
		}
		data, err := os.ReadFile(latest)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=\""+filepath.Base(latest)+"\"")
		w.Write(data)
	})
}
