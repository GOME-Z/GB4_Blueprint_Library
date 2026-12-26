package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
)

// v1.0.29: 高速化
// - 設計図詳細（extractDetail/extraDetail/collectEditFields/サムネイル）は
//   内容ハッシュでキャッシュし、refreshのたびに再計算しない。
//   CSV読込結果が変わったらキャッシュを捨てる（名前表示が変わるため）。
// - ライブラリ一括削除を1リクエスト化（従来は1件ずつPOST→最後に全再取得）。

type entryDetail struct {
	parts, mats, colors, paint, partPaint []string
	bpPaint, weather, decal               []string
	flags                                 string
	editFields                            []EditField
	thumb                                 string
}

var (
	detailCacheMu  sync.Mutex
	detailCache    = map[string]entryDetail{}
	detailCacheCSV string
)

func csvSignature() string {
	sig := csvFolder
	for _, f := range csvLoadedFiles {
		sig += "|" + f
		if st, err := os.Stat(f); err == nil {
			sig += st.ModTime().String()
		}
	}
	return sig
}

func cachedDetail(raw []byte, withEdit bool) entryDetail {
	sum := sha256.Sum256(raw)
	key := hex.EncodeToString(sum[:16])
	if withEdit {
		key += "|edit"
	}
	sig := csvSignature() + "|lang=" + getLang() // 言語切替で詳細ラベルが変わるため
	detailCacheMu.Lock()
	if sig != detailCacheCSV {
		detailCache = map[string]entryDetail{}
		detailCacheCSV = sig
	}
	if d, ok := detailCache[key]; ok {
		detailCacheMu.Unlock()
		return d
	}
	detailCacheMu.Unlock()

	var d entryDetail
	d.parts, d.mats, d.colors, d.paint, d.partPaint = extractDetail(raw)
	d.bpPaint, d.weather, d.decal, d.flags = extraDetail(raw)
	if withEdit {
		d.editFields = collectEditFields(raw)
	}
	if pngBytes := thumbnailPNG(raw); pngBytes != nil {
		d.thumb = "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	}

	detailCacheMu.Lock()
	if len(detailCache) > 2000 {
		detailCache = map[string]entryDetail{}
	}
	detailCache[key] = d
	detailCacheMu.Unlock()
	return d
}

func applyDetail(e *Entry, raw []byte, withEdit bool) {
	d := cachedDetail(raw, withEdit)
	e.Parts, e.Mats, e.Colors, e.Paint, e.Parts2 = d.parts, d.mats, d.colors, d.paint, d.partPaint
	e.BPPaint, e.Weather, e.Decal, e.Flags = d.bpPaint, d.weather, d.decal, d.flags
	e.EditFields = d.editFields
	e.Thumb = d.thumb
}

// 並列実行（最大8並列）。結果の順序は呼び出し側で保つ。
func parallelFor(n int, fn func(i int)) {
	if n == 0 {
		return
	}
	workers := 8
	if n < workers {
		workers = n
	}
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			fn(i)
		}(i)
	}
	wg.Wait()
}

func registerBulkHandlers(mux *http.ServeMux, lib Library) {
	// ライブラリ設計図・ジオラマの一括削除（1リクエスト）
	mux.HandleFunc("/api/delete-bulk", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Files []string
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": tr("リクエストが読めませんでした")})
			return
		}
		deleted := 0
		var firstErr string
		for _, f := range req.Files {
			base := filepath.Base(f)
			if filepath.Ext(base) != ".gb4bp" && filepath.Ext(base) != ".gb4dio" {
				if firstErr == "" {
					firstErr = tr("削除できないファイルです: ") + base
				}
				continue
			}
			if err := deleteLibraryFile(lib.Folder, base); err != nil {
				if firstErr == "" {
					firstErr = err.Error()
				}
				continue
			}
			deleted++
		}
		resp := map[string]any{"ok": true, "deleted": deleted}
		if firstErr != "" {
			resp["error"] = firstErr
		}
		json.NewEncoder(w).Encode(resp)
	})
}

// セーブ書込をアトミック化（一時ファイル＋rename）。書込中のクラッシュで
// セーブが壊れるのを防ぐ（v1.0.29）。
var saveWriteMu sync.Mutex

func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp-gb4lib"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
