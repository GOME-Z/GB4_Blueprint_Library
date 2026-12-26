package main

// v1.0.28: Check Updateで同じ名前のEXEに上書き更新する。
// 配布EXE名は固定名 GB4_Blueprint_Library.exe。
// Windowsでは実行中EXEを直接上書きできないため、
// 新EXEを一時ファイルにダウンロード→実行中EXEを .old にリネーム→
// 一時ファイルを元のEXE名・場所に配置する。失敗時は旧EXEを戻す。
// .old は次回起動時に削除する。

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const fixedExeName = "GB4_Blueprint_Library.exe"

// cleanupOldExe は前回更新で残った .old を削除する（起動時）。
func cleanupOldExe() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	os.Remove(exe + ".old")
}

// replaceCurrentExe は tmpPath の新EXEで実行中EXEを同じ名前・場所に置き換える。
func replaceCurrentExe(tmpPath string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	// 新EXEの簡易検証（MZヘッダ）
	f, err := os.Open(tmpPath)
	if err != nil {
		return "", err
	}
	head := make([]byte, 2)
	_, rerr := f.Read(head)
	f.Close()
	if rerr != nil || head[0] != 'M' || head[1] != 'Z' {
		os.Remove(tmpPath)
		return "", fmt.Errorf(tr("ダウンロードしたファイルがEXEではありません"))
	}
	oldPath := exe + ".old"
	os.Remove(oldPath)
	if err := os.Rename(exe, oldPath); err != nil {
		return "", fmt.Errorf(tr("現在のEXEを退避できませんでした: %w"), err)
	}
	if err := os.Rename(tmpPath, exe); err != nil {
		// 失敗時は旧EXEを戻す
		os.Rename(oldPath, exe)
		return "", fmt.Errorf(tr("新しいEXEを配置できませんでした: %w"), err)
	}
	if runtime.GOOS != "windows" {
		os.Chmod(exe, 0o755)
	}
	return exe, nil
}

// restartSelf は置き換え後のEXEを起動して自分を終了する。
func restartSelf() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe)
	cmd.Dir = filepath.Dir(exe)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { os.Exit(0) }()
	return nil
}

func isExeAsset(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), ".exe")
}
