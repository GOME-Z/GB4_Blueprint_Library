package main

// v1.0.45: ライブラリ並び替え（名前順／追加日時順／サイズ順／
// 手動ドラッグ）と、ライブラリジオラマ名表示の修正。
//
// ジオラマ名バグ: libDioramas がファイル内最初の BP_SM_D_OBJ
// （サブオブジェクトの場合がある）から名前を拾っていたため、
// 名前が空（ファイル名表示）／誤表示になっていた。検証済み
// 尾部ヘッダ findValidatedDioramaTail を使うよう修正（main.go）。
//
// 並び替えの選択状態と手動順序は config.json に保存する。

import (
	"encoding/json"
	"net/http"
	"path/filepath"
)

type sortStateJSON struct {
	Mode  string   `json:"mode"`
	Desc  bool     `json:"desc"`
	Order []string `json:"order"`
}

func sortState() sortStateJSON {
	c := loadAppConfig()
	mode := c.SortMode
	switch mode {
	case "name", "added", "size", "manual":
	default:
		mode = "manual"
	}
	order := c.ManualOrder
	if order == nil {
		order = []string{}
	}
	return sortStateJSON{Mode: mode, Desc: c.SortDesc, Order: order}
}

func registerSortHandlers(mux *http.ServeMux) {
	mux.HandleFunc("/api/sort", func(w http.ResponseWriter, r *http.Request) {
		var req sortStateJSON
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		switch req.Mode {
		case "name", "added", "size", "manual":
		default:
			req.Mode = "manual"
		}
		// 手動順序はファイル名だけを保持する（パス混入防止）。
		order := make([]string, 0, len(req.Order))
		seen := map[string]bool{}
		for _, f := range req.Order {
			base := filepath.Base(f)
			if base != "." && base != "" && !seen[base] {
				seen[base] = true
				order = append(order, base)
			}
		}
		c := loadAppConfig()
		c.SortMode = req.Mode
		c.SortDesc = req.Desc
		c.ManualOrder = order
		if err := saveAppConfig(c); err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
}
