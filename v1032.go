package main

// v1.0.32: 多言語対応（日本語 ja / 英語 en / 繁體中文 zh-Hant）。
// v1.0.35: 简体中文 zh-Hans を追加し4言語になった。
//
// - GUIで言語を選択式（デフォルト日本語）。選択は config.json に保存し、
//   次回起動時も維持する。セーブからの言語判定はしない。
// - UI文字列は日本語原文をキーとする辞書（i18nDict）で翻訳する。
//   辞書にない文字列は日本語のまま表示される（フォールバック）。
// - パーツ名は内蔵名を廃止し、part_names.csv 参照のみ。
//   CSV新形式は3列「言語略称,ID,名前」（ja/en/zh-Hant/zh-Hans）。
//   未知の言語コードの行は読み飛ばす（v1.0.35。以前は日本語へ
//   混入して ja 行を上書きしていた）。
//   旧2列「ID,名前」は ja として扱う（移行互換）。
//   選択言語の行がなければID表示（他言語へフォールバックしない）。

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
)

// 対応言語（BCP 47）
const (
	langJA     = "ja"
	langEN     = "en"
	langZHHant = "zh-Hant"
	langZHHans = "zh-Hans"
)

// normalizeLang はUI言語設定用。未知の値はデフォルトの日本語に落とす。
func normalizeLang(s string) string {
	if lang, ok := parseCSVLang(s); ok {
		return lang
	}
	return langJA
}

// parseCSVLang はCSVの言語略称を厳格に判定する（v1.0.35）。
// 受理するのは ja / en / zh-Hant / zh-Hans と、繁體のエイリアス
// zh-TW・zh-HK、簡体のエイリアス zh-CN・zh-SG のみ（大文字小文字は
// 区別しない）。それ以外（zh 単独、fr、ja-JP 等）は未知として
// false を返し、呼び出し側で読み飛ばす。日本語へは混入させない。
func parseCSVLang(s string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case langJA:
		return langJA, true
	case langEN:
		return langEN, true
	case "zh-hant", "zh-tw", "zh-hk":
		return langZHHant, true
	case "zh-hans", "zh-cn", "zh-sg":
		return langZHHans, true
	default:
		return "", false
	}
}

var (
	langMu      sync.RWMutex
	currentLang = normalizeLang(loadAppConfig().Language)
)

func getLang() string {
	langMu.RLock()
	defer langMu.RUnlock()
	return currentLang
}

func setLang(lang string) error {
	lang = normalizeLang(lang)
	langMu.Lock()
	currentLang = lang
	langMu.Unlock()
	c := loadAppConfig()
	c.Language = lang
	if err := saveAppConfig(c); err != nil {
		return err
	}
	logInfof("言語切替: %s", lang)
	return nil
}

// tr は日本語原文を選択言語へ翻訳する。ja または辞書にない場合は原文のまま。
func tr(s string) string {
	lang := getLang()
	if lang == langJA {
		return s
	}
	if pair, ok := i18nDict[s]; ok {
		switch lang {
		case langEN:
			return pair[0]
		case langZHHans:
			return pair[2]
		default:
			return pair[1]
		}
	}
	return s
}

// i18nJSONForJS は現在言語の辞書（日本語原文→訳文）をJS用JSONで返す。
func i18nJSONForJS() string {
	lang := getLang()
	m := map[string]string{}
	if lang != langJA {
		idx := 0
		if lang == langZHHant {
			idx = 1
		} else if lang == langZHHans {
			idx = 2
		}
		for ja, pair := range i18nDict {
			m[ja] = pair[idx]
		}
	}
	data, _ := json.Marshal(m)
	return string(data)
}

func registerLanguageHandler(mux *http.ServeMux) {
	mux.HandleFunc("/api/language", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Language string }
		json.NewDecoder(r.Body).Decode(&req)
		if err := setLang(req.Language); err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "language": getLang()})
	})
}

// partNameFor は選択言語のCSV行からパーツ名を引く。なければ空文字。
func partNameFor(id string) (string, bool) {
	byLang := partNames[getLang()]
	if byLang == nil {
		return "", false
	}
	name, ok := byLang[id]
	return name, ok
}
