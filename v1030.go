package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// v1.0.30: ライブラリから削除した項目が、旧フォルダ（exe横・作業
// フォルダ・Temp展開先）からの自動取り込みで復活しないよう、
// 削除したファイル名をライブラリフォルダ内に記録する（墓標）。
// 明示的に再保存・取り込みした場合は記録を消すので、意図した
// 再登録は妨げない。
const deletedLibraryFile = ".deleted_library_files.json"

var deletedLibraryMu sync.Mutex

func loadDeletedLibraryFiles(folder string) map[string]bool {
	out := map[string]bool{}
	raw, err := os.ReadFile(filepath.Join(folder, deletedLibraryFile))
	if err != nil {
		return out
	}
	var names []string
	if json.Unmarshal(raw, &names) == nil {
		for _, n := range names {
			out[filepath.Base(n)] = true
		}
	}
	return out
}

func saveDeletedLibraryFiles(folder string, set map[string]bool) error {
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	names := make([]string, 0, len(set))
	for n := range set {
		names = append(names, n)
	}
	sort.Strings(names)
	raw, err := json.MarshalIndent(names, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(folder, deletedLibraryFile+".tmp")
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(folder, deletedLibraryFile))
}

func recordDeletedLibraryFile(folder, name string) error {
	deletedLibraryMu.Lock()
	defer deletedLibraryMu.Unlock()
	set := loadDeletedLibraryFiles(folder)
	set[filepath.Base(name)] = true
	return saveDeletedLibraryFiles(folder, set)
}

func clearDeletedLibraryFile(folder, name string) {
	deletedLibraryMu.Lock()
	defer deletedLibraryMu.Unlock()
	set := loadDeletedLibraryFiles(folder)
	if set[filepath.Base(name)] {
		delete(set, filepath.Base(name))
		saveDeletedLibraryFiles(folder, set)
	}
}

// ライブラリ項目を削除し、削除記録を残す。
func deleteLibraryFile(folder, name string) error {
	base := filepath.Base(name)
	if err := os.Remove(filepath.Join(folder, base)); err != nil {
		return err
	}
	removeOriginSidecar(filepath.Join(folder, base))
	return recordDeletedLibraryFile(folder, base)
}

// ライブラリジオラマファイル内の本物の尾部ヘッダ位置を探す。
// 先頭の BP_SM_D_OBJ はサブオブジェクトの場合があるため、
// スロット番号・日時・名前で検証する。
func findValidatedDioramaTail(data []byte) int {
	for i := 16; i+16 < len(data); i++ {
		if string(data[i:i+11]) != "BP_SM_D_OBJ" {
			continue
		}
		hdr := i - 16
		idx := i32(data, hdr)
		ticks := i64(data, hdr+4)
		if idx < 0 || idx > 9 || ticks < 637000000000000000 || ticks > 660000000000000000 {
			continue
		}
		end := i
		for end < len(data) && data[end] != 0 {
			end++
		}
		if nm, _, ok := fstringName(data, end+1); ok && nm != "" {
			return hdr
		}
	}
	return -1
}
