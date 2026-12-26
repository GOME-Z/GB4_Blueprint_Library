package main

// v1.0.22: ゲーム起動中／セーブ使用中の検出と、セーブ変更操作のブロック。
//
// 検出方法:
//   - ゲームプロセス: Windowsで tasklist により GB4-Win64-Shipping.exe
//     の存在を確認する（追加依存なし）。tasklistが失敗した場合は
//     「起動していない」とみなし、誤ブロックしない。
//   - セーブファイルのロック: 書き込み用に開けるか試し、共有違反
//     （他のプロセスが使用中）の場合だけ「使用中」とみなす。
//     ファイルが無い・権限不足など他の理由ではブロックしない。
//   - Windows以外（Linuxテスト等）ではプロセス検出を行わず、
//     誤ブロックしない。
// テスト用に環境変数 GB4LIB_FORCE_GAME_RUNNING=1 /
// GB4LIB_FORCE_SAVE_LOCKED=1 で検出状態を再現できる。

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

const gameProcessName = "GB4-Win64-Shipping.exe"

func gameRunning() bool {
	if os.Getenv("GB4LIB_FORCE_GAME_RUNNING") == "1" {
		return true
	}
	if runtime.GOOS != "windows" {
		return false
	}
	out, err := exec.Command("tasklist", "/FI", "IMAGENAME eq "+gameProcessName, "/NH").Output()
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(out)), strings.ToLower(gameProcessName))
}

func saveFileLocked(path string) bool {
	if os.Getenv("GB4LIB_FORCE_SAVE_LOCKED") == "1" {
		return true
	}
	if path == "" {
		return false
	}
	if _, err := os.Stat(path); err != nil {
		return false
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		// Windowsの共有違反（ERROR_SHARING_VIOLATION=32）だけを
		// 「使用中」とみなす。それ以外（読み取り専用等）は
		// ここではブロックせず、実際の書き込みエラーに任せる。
		msg := strings.ToLower(err.Error())
		return strings.Contains(msg, "being used by another process") ||
			strings.Contains(msg, "sharing violation")
	}
	f.Close()
	return false
}

// saveWriteBlockReason は、セーブを変更してよいか調べ、
// ブロックすべきなら理由（日本語）を返す。空文字なら実行可能。
func saveWriteBlockReason(savePath string) string {
	if gameRunning() {
		return tr("ゲームが起動中のため、セーブデータを変更する操作はできません。ゲームを終了してから「更新」を押してください。")
	}
	if saveFileLocked(savePath) {
		return tr("セーブファイルが使用中のため、セーブデータを変更する操作はできません。ゲームや他のソフトを終了してから「更新」を押してください。")
	}
	return ""
}

// guardSaveWrite はセーブ変更系エンドポイントの実行直前に呼ぶ。
// ブロック時はエラーJSONを書いて true を返す（呼び出し側は即 return）。
func guardSaveWrite(w http.ResponseWriter, savePath string) bool {
	if reason := saveWriteBlockReason(savePath); reason != "" {
		json.NewEncoder(w).Encode(map[string]any{"error": reason, "blocked": true})
		return true
	}
	return false
}
