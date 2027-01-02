package main

// v1.0.43: アイテムパックDLC受領フラグの除去機能。
//
// 他アカウントのセーブをSteam版で開始しようとすると
// 「追加コンテンツの必要なデータのため、使用できません」で弾かれる
// 原因は、アイテムパック受領フラグ5件
// （GAMEFLG_GET_DLC_RX78RECI / BOOST100 / BOOST500 /
//   STARTDASH_PACK / REINFORCE_PACK）だった。
// 5件を削除した検証セーブで実機開始確認済み（2 Jan 2027）。
//
// UIでは「もっと詳しく表示する」チェックONのときだけ操作UIを表示する。
// 除去はフラグマップ（件数付き連続マップ: [件数i32]
// [名前FString][値i32] の繰り返し）から該当エントリを削除し、
// 件数を更新する。除去前に自動バックアップを作成し、
// ゲーム起動中／セーブ使用中は既存ガードでブロックする。

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
)

// dlcItemPackFlags は除去対象のアイテムパック受領フラグ。
var dlcItemPackFlags = []string{
	"GAMEFLG_GET_DLC_RX78RECI",
	"GAMEFLG_GET_DLC_BOOST100",
	"GAMEFLG_GET_DLC_BOOST500",
	"GAMEFLG_GET_DLC_STARTDASH_PACK",
	"GAMEFLG_GET_DLC_REINFORCE_PACK",
}

type gameFlagEntry struct {
	Name  string
	Start int // 名前FStringの長さフィールド位置
	End   int // 値i32の直後
	Value int
}

// locateGameFlagMap は GAMEFLG フラグマップを探す。
// マップは [件数i32] の後に [名前FString][値i32] が件数分連続する。
// GAMEFLG_ の出現位置を候補として全て検証し、件数分を最後まで
// 辿れて全エントリが GAMEFLG_ で始まる候補のうち件数最大のものを
// 採用する（マップ途中のエントリを先頭と誤認しないため）。
func locateGameFlagMap(data []byte) (countOff int, entries []gameFlagEntry, err error) {
	needle := []byte("GAMEFLG_")
	bestCount := -1
	for search := 0; ; {
		idx := bytes.Index(data[search:], needle)
		if idx < 0 {
			break
		}
		nameOff := search + idx
		search = nameOff + 1
		start := nameOff - 4 // 名前FStringの長さフィールド
		cOff := start - 4    // 件数フィールド
		if cOff < 0 {
			continue
		}
		count := i32(data, cOff)
		if count < 20 || count > 2000 || count <= bestCount {
			continue
		}
		pos := start
		var cand []gameFlagEntry
		ok := true
		for k := 0; k < count; k++ {
			name, nameBytes, valid := fstringName(data, pos)
			if !valid || len(name) < len("GAMEFLG_") || name[:len("GAMEFLG_")] != "GAMEFLG_" {
				ok = false
				break
			}
			end := pos + 4 + nameBytes + 4
			if end > len(data) {
				ok = false
				break
			}
			cand = append(cand, gameFlagEntry{
				Name:  name,
				Start: pos,
				End:   end,
				Value: i32(data, end-4),
			})
			pos = end
		}
		if ok {
			bestCount = count
			countOff = cOff
			entries = cand
		}
	}
	if entries == nil {
		return 0, nil, fmt.Errorf(tr("フラグマップが見つかりませんでした"))
	}
	return countOff, entries, nil
}

// dlcItemPackFlagsPresent は対象5フラグのうちセーブ内にあるものを返す。
func dlcItemPackFlagsPresent(data []byte) ([]string, error) {
	_, entries, err := locateGameFlagMap(data)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, e := range entries {
		have[e.Name] = true
	}
	var present []string
	for _, name := range dlcItemPackFlags {
		if have[name] {
			present = append(present, name)
		}
	}
	return present, nil
}

// removeDLCItemPackFlags は対象フラグのエントリを削除し、
// 件数を更新したセーブを返す。除去したフラグ名も返す。
// 対象が無い場合は out=nil、removed=nil。
func removeDLCItemPackFlags(data []byte) (out []byte, removed []string, err error) {
	countOff, entries, err := locateGameFlagMap(data)
	if err != nil {
		return nil, nil, err
	}
	target := map[string]bool{}
	for _, name := range dlcItemPackFlags {
		target[name] = true
	}
	var drop []gameFlagEntry
	var keepNames []string
	for _, e := range entries {
		if target[e.Name] {
			drop = append(drop, e)
			removed = append(removed, e.Name)
		} else {
			keepNames = append(keepNames, e.Name)
		}
	}
	if len(drop) == 0 {
		return nil, nil, nil
	}
	out = append([]byte{}, data...)
	// 後ろから削除してオフセットをずらさない。
	for i := len(drop) - 1; i >= 0; i-- {
		out = append(out[:drop[i].Start], out[drop[i].End:]...)
	}
	binary.LittleEndian.PutUint32(out[countOff:], uint32(len(entries)-len(drop)))
	// 自己検証: 再度マップを辿り、件数・残存エントリ・対象不在を確認する。
	_, after, err := locateGameFlagMap(out)
	if err != nil {
		return nil, nil, fmt.Errorf(tr("除去後の検証に失敗しました: %v"), err)
	}
	if len(after) != len(keepNames) {
		return nil, nil, fmt.Errorf(tr("除去後の検証に失敗しました: 件数が一致しません"))
	}
	for i, e := range after {
		if e.Name != keepNames[i] || target[e.Name] {
			return nil, nil, fmt.Errorf(tr("除去後の検証に失敗しました: エントリが一致しません"))
		}
	}
	return out, removed, nil
}

func registerDLCFlagHandlers(mux *http.ServeMux, lib Library) {
	// 対象フラグの有無を返す（読み取り専用）。
	mux.HandleFunc("/api/dlc-flags", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ SavePath string }
		json.NewDecoder(r.Body).Decode(&req)
		target := req.SavePath
		if target == "" {
			target = defaultSavePath()
		}
		data, err := os.ReadFile(target)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		present, err := dlcItemPackFlagsPresent(data)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		if present == nil {
			present = []string{}
		}
		json.NewEncoder(w).Encode(map[string]any{
			"flags": dlcItemPackFlags, "present": present})
	})
	// 対象フラグを除去する。バックアップ作成後に原子的に書き込む。
	mux.HandleFunc("/api/dlc-flags-remove", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ SavePath string }
		json.NewDecoder(r.Body).Decode(&req)
		target := req.SavePath
		if target == "" {
			target = defaultSavePath()
		}
		if guardSaveWrite(w, target) {
			return
		}
		saveWriteMu.Lock()
		defer saveWriteMu.Unlock()
		data, err := os.ReadFile(target)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		out, removed, err := removeDLCItemPackFlags(data)
		if err != nil {
			logErrorf("DLCフラグ除去: %v", err)
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		if len(removed) == 0 {
			json.NewEncoder(w).Encode(map[string]any{
				"error": tr("対象フラグはありません。除去の必要はありません。")})
			return
		}
		backup, err := createSaveBackup(lib.Folder, data, "DLCフラグ除去")
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{
				"error": tr("バックアップに失敗しました: ") + err.Error()})
			return
		}
		if err := writeFileAtomic(target, out); err != nil {
			logErrorf("DLCフラグ除去: 書込失敗 err=%v", err)
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		logInfof("DLCフラグ除去完了: %v バックアップ=%s", removed, filepath.Base(backup))
		json.NewEncoder(w).Encode(map[string]any{
			"ok": true, "removed": removed, "backup": backup})
	})
}
