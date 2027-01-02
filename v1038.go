package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sort"
)

// ---- パーツGUID張り替え（v1.0.38） ----
//
// 他セーブ由来の設計図は、各パーツブロックが移行元セーブの個体GUIDを
// 参照したままになる。ゲームはパーツ種別（ID）の所持ではなく個体GUIDの
// 一致でスロット表示を判定するため、種類を所持していても「---」になる
// （31 Dec 2026 実機確認: BP GUIDを所持個体へ置換すると表示された）。
//
// Hsu指定フロー:
//  1. 書き戻し時にパーツGUID一致チェック。一致ならそのまま。
//  2. 不一致なら注意書き表示、自動張り替えするか yes/no。
//     no ならそのまま書き戻す。
//  3. 同一パーツIDの所持個体へ張り替え。未所持は注意書き表示して
//     そのまま書き戻す。候補1件ならそのまま張り替え。
//  4. 候補複数なら一番レベルが高い個体を自動選択。同列ならGUIDが
//     一番小さい個体（16バイト列の辞書順で最小）を自動選択。
//  5. 終了後、張り替え失敗パーツ一覧を表示。OKで終わる。
//
// レベル判定: 所持一覧エントリのID直後 i64 は経験値で、47段階の離散値
// （0,10,22,36,…,126916）を取る。レベルは経験値に対して単調なので、
// 経験値最大の個体が最高レベル個体になる。同値の場合はGUID辞書順最小。
//
// ライブラリファイルは変更しない。書き戻し時のみ変換する。

type invInstance struct {
	id   string
	guid [16]byte
	exp  int64
}

// parseInventory はセーブ全体から所持個体一覧を拾う。
// エントリ形式: [04 00 00 00][GUID16][00×16][ID長 i32][ID][00][経験値 i64]…
func parseInventory(data []byte) (byID map[string][]invInstance, owned map[[16]byte]bool) {
	byID = map[string][]invInstance{}
	owned = map[[16]byte]bool{}
	for _, loc := range partIDMatches(data) {
		s := loc[0]
		id := string(data[loc[0]:loc[1]])
		if s < 40 || i32(data, s-4) != len(id)+1 {
			continue
		}
		if !bytes.Equal(data[s-20:s-4], make([]byte, 16)) {
			continue
		}
		if i32(data, s-40) != 4 {
			continue
		}
		var guid [16]byte
		copy(guid[:], data[s-36:s-20])
		exp := int64(0)
		if e := s + len(id) + 1; e+8 <= len(data) {
			exp = int64(binary.LittleEndian.Uint64(data[e:]))
		}
		byID[id] = append(byID[id], invInstance{id: id, guid: guid, exp: exp})
		owned[guid] = true
	}
	return byID, owned
}

// chooseInstance は張り替え先を選ぶ。経験値（レベル相当）最大、
// 同値ならGUID 16バイト列の辞書順で最小。
func chooseInstance(cands []invInstance) invInstance {
	best := cands[0]
	for _, c := range cands[1:] {
		if c.exp > best.exp || (c.exp == best.exp && bytes.Compare(c.guid[:], best.guid[:]) < 0) {
			best = c
		}
	}
	return best
}

type guidPart struct {
	label string // 部位ラベル（頭／射撃武器／BP1 等、翻訳済み）
	id    string
	guid  [16]byte
	start int // ブロック範囲（置換対象）
	end   int
	isBP  bool
}

var zeroGUID [16]byte

// blockGUID はブロック末尾付近から個体GUIDを抽出する。
// メイン: [GUID][フィールド0/1][種別1/2][次ID長] 次スロットID（空はNone）
// 武器・盾: [GUID][種別1/3][次ID長] 次スロットID（空はNone）
// BP: [GUID][00×8][03][ID長] 次ブロックID（最後のBPは後ろがゼロ埋め）
func blockGUID(raw []byte, start, end int, isBP bool) ([16]byte, bool) {
	if isBP {
		// BPブロック内の "None" FString（長さ5）の46バイト後が個体GUID。
		// 実サンプル112ブロックで検証済み（v1.0.39）。最後のBPは後続が
		// スキル部で、GUID直後が [00×40] の場合と [00×8][02 00 00 00]…
		// の場合があり、後者では旧来のゼロ埋め探索が漏れていた
		// （サキエルBP8、31 Dec 2026）。
		for p := start; p+70 <= end; p++ {
			if i32(raw, p) == 5 && string(raw[p+4:p+8]) == "None" && raw[p+8] == 0 {
				var g [16]byte
				copy(g[:], raw[p+46:p+62])
				if g != zeroGUID && bytes.Equal(raw[p+62:p+70], make([]byte, 8)) {
					return g, true
				}
				break
			}
		}
		// フォールバック: 次BPがある場合は末尾-32がGUID。
		if end < len(raw) && end-32 >= start {
			var g [16]byte
			copy(g[:], raw[end-32:end-16])
			return g, true
		}
		// 最後のBP: [GUID][00×40][長さ i32][04 00 00 00][s_スキル名…]
		for p := start; p+60 <= end; p++ {
			if bytes.Equal(raw[p+16:p+56], make([]byte, 40)) &&
				i32(raw, p+60) == 4 {
				var g [16]byte
				copy(g[:], raw[p:p+16])
				if g != zeroGUID {
					return g, true
				}
			}
		}
		return zeroGUID, false
	}
	// メイン／武器: スロット末尾の構造で抽出する。
	//   メイン: [GUID][フィールド i32 = 0/1][種別 i32 = 1/2][次ID長 i32][次ID]
	//   武器・盾: [GUID][種別 i32 = 1/3][次ID長 i32][次ID]
	// 次IDは次スロットのパーツID、空スロットなら "None"。
	//
	// 旧実装はブロック末尾（次パーツID）からの固定オフセットで、
	// メインのフィールドが非ゼロ（=1）のとき4バイトずれたGUIDを
	// 抽出し、張り替えでフィールドを上書きしてセーブを認識不能に
	// していた（2027-01-02 まほぽよ、実機で頭ブロックが原因と確定）。
	// また次スロットが空（None）の場合、ブロック範囲に空スロットが
	// 含まれて末尾がずれ、バックパック・武器のGUIDがゼロ扱いで
	// 張り替えから漏れていた。構造アンカー方式なら空スロットが
	// 挟まっても、空スロット側のゼロGUIDは候補から外れる。
	// 全サンプル623設計図・全ブロックで候補が一意（同一GUIDの
	// スキル項目が候補になる既定機体のみ複数、最後が最終GUID）。
	isWeapon := start+2 <= len(raw) && string(raw[start:start+2]) == "Eq"
	var found [16]byte
	ok := false
	for p := start + 200; p+24 <= end; p++ {
		var guid [16]byte
		copy(guid[:], raw[p:p+16])
		if guid == zeroGUID {
			continue
		}
		nz := 0
		for _, c := range guid {
			if c != 0 {
				nz++
			}
		}
		if nz < 8 {
			continue
		}
		var typ, ln, idOff int
		if isWeapon {
			typ, ln, idOff = i32(raw, p+16), i32(raw, p+20), p+24
			if typ != 1 && typ != 3 {
				continue
			}
		} else {
			field := i32(raw, p+16)
			typ, ln, idOff = i32(raw, p+20), i32(raw, p+24), p+28
			if (field != 0 && field != 1) || (typ != 1 && typ != 2) {
				continue
			}
			if idOff > end {
				continue
			}
		}
		if ln < 5 || ln > 20 || idOff+ln > len(raw) || raw[idOff+ln-1] != 0 {
			continue
		}
		next := string(raw[idOff : idOff+ln-1])
		if next != "None" && partIDRe.FindString(next) != next {
			continue
		}
		found, ok = guid, true // 最後の候補（最終GUID）を採用
	}
	return found, ok
}

// blueprintGUIDParts は設計図レコード内の全パーツ（メイン6・武器・盾・BP）
// とその個体GUIDを列挙する。GUIDゼロ（空スロット等）は除く。
func blueprintGUIDParts(raw []byte) []guidPart {
	var out []guidPart
	blocks := partBlocks(raw)
	bps := bpBlocks(raw)
	firstBP := len(raw)
	if len(bps) > 0 {
		firstBP = bps[0].start
	}
	for _, b := range blocks {
		end := b.end
		if end > firstBP {
			end = firstBP
		}
		g, ok := blockGUID(raw, b.start, end, false)
		if !ok || g == zeroGUID {
			continue
		}
		out = append(out, guidPart{label: b.tab, id: b.id, guid: g, start: b.start, end: end})
	}
	for i, bp := range bps {
		end := len(raw)
		if i+1 < len(bps) {
			end = bps[i+1].start
		}
		g, ok := blockGUID(raw, bp.start, end, true)
		if !ok || g == zeroGUID {
			continue
		}
		out = append(out, guidPart{label: bp.tab, id: bp.id, guid: g, start: bp.start, end: end, isBP: true})
	}
	return out
}

type guidRemapFailure struct {
	Blueprint string `json:"blueprint"`
	Label     string `json:"label"`
	PartID    string `json:"partId"`
	Reason    string `json:"reason"`
}

type guidRemapResult struct {
	raw      []byte
	mismatch int // GUID不一致パーツ数
	remapped int // 張り替え成功パーツ数
	failures []guidRemapFailure
}

// guidMatchesPart はGUIDが同一パーツIDの所持個体と一致するか。
// GUIDが所持一覧にあっても別パーツIDの個体なら不一致として扱う
// （EqMG_Crw522 が EqHG_Crw101 個体のGUIDを参照していた事例、
// 31 Dec 2026）。ゲーム表示はGUID一致で通る可能性があるが、
// 性能等が別個体に紐づくため同一ID個体へ張り替える。
func guidMatchesPart(p guidPart, byID map[string][]invInstance) bool {
	for _, c := range byID[p.id] {
		if c.guid == p.guid {
			return true
		}
	}
	return false
}

// dupOwnedExtra は、非BPパーツが同一ID・同一GUIDで2枠目以降に現れる
// 場合に true。同一機体内で非BPの2枠が同一個体GUIDを共有すると、
// ゲーム内で武器等が「選択されていない」表示になる（31 Dec 2026
// Hsu実機報告。旧版張り替えが同一ID複数枠を同じ最良個体へ寄せていた）。
// BPは所持1個体を複数枠で共有するのが通常（実サンプル77組）なので除く。
// 原本セーブ（他者セーブ含む）に非BP同ID同一GUIDの例は無かった。
func dupOwnedExtra(parts []guidPart, idx int, byID map[string][]invInstance) bool {
	p := parts[idx]
	if p.isBP || !guidMatchesPart(p, byID) {
		return false
	}
	for _, q := range parts[:idx] {
		if !q.isBP && q.id == p.id && q.guid == p.guid {
			return true
		}
	}
	return false
}

// analyzeGUIDMismatch は書き戻し前の不一致件数を数える（変換しない）。
// 非BP同ID同一GUIDの2枠目以降（旧版で潰れた分）も不一致として数え、
// 張り替えで別個体へ振り直せるようにする。
func analyzeGUIDMismatch(raw []byte, byID map[string][]invInstance) int {
	parts := blueprintGUIDParts(raw)
	n := 0
	for i, p := range parts {
		if !guidMatchesPart(p, byID) || dupOwnedExtra(parts, i, byID) {
			n++
		}
	}
	return n
}

// sortedInstances は候補列を張り替え優先順（経験値降順、同点GUID昇順）
// に並べる。chooseInstance と同じ規則の列挙版（v1.0.41）。
func sortedInstances(cands []invInstance) []invInstance {
	out := make([]invInstance, len(cands))
	copy(out, cands)
	sort.Slice(out, func(a, b int) bool {
		if out[a].exp != out[b].exp {
			return out[a].exp > out[b].exp
		}
		return bytes.Compare(out[a].guid[:], out[b].guid[:]) < 0
	})
	return out
}

// remapBlueprintGUIDs は不一致GUIDを同一パーツIDの所持個体へ張り替える。
// 同一外国GUIDが複数ブロックで共有される場合は同じ張り替え先へ寄せる。
// ブロック内のGUID全出現（スキル項目＋最終GUID）を置換し、ゼロGUIDは
// そのまま。未所持パーツは失敗として記録し、そのまま残す。
//
// v1.0.41: 非BPでは異なる外国GUIDに異なる所持個体を割り当てる。
// 旧版は同一ID複数枠（武器2枠等）を同じ最良個体へ寄せ、ゲーム内で
// 「選択されていない」表示になっていた。候補列（経験値降順、同点GUID
// 昇順）を順に消費し、機体内で既に使われているGUID（一致済み枠・
// 張り替え済み枠・未所持で残る枠の所持GUID）は避ける。個体が足りない
// 分は重ねずに「所持個体不足」で失敗一覧へ出す。BPは所持1個体の複数枠
// 共有が通常のため一意性制約の対象外。割当は設計図単位（一括書き戻し
// でも設計図をまたいだ個体共有は原本でも通常のため消費しない）。
func remapBlueprintGUIDs(raw []byte, blueprintName string,
	byID map[string][]invInstance, owned map[[16]byte]bool) guidRemapResult {
	out := make([]byte, len(raw))
	copy(out, raw)
	res := guidRemapResult{raw: out}
	parts := blueprintGUIDParts(raw)
	// 機体内で使用中（非BP）のGUID。初期値は一致済み枠（重複の2枠目
	// 以外）と、候補ゼロで失敗して残る枠が参照する所持GUID。
	used := map[[16]byte]bool{}
	for i, p := range parts {
		if p.isBP {
			continue
		}
		if guidMatchesPart(p, byID) && !dupOwnedExtra(parts, i, byID) {
			used[p.guid] = true
		}
		if len(byID[p.id]) == 0 && owned[p.guid] {
			used[p.guid] = true
		}
	}
	// 外国GUID+パーツID → 張り替え先（同一ID間の共有参照を保持。
	// 同じ外国GUIDでもIDが違えば別個体へ張り替える）。
	// 重複潰れの振り直しは枠ごとに別キー（occ>0）で別個体を取る。
	type guidKey struct {
		guid [16]byte
		id   string
		occ  int
	}
	target := map[guidKey][16]byte{}
	failed := map[guidKey]string{}
	for i, p := range parts {
		dup := dupOwnedExtra(parts, i, byID)
		if guidMatchesPart(p, byID) && !dup {
			continue
		}
		res.mismatch++
		key := guidKey{guid: p.guid, id: p.id}
		if dup {
			key.occ = i + 1
		}
		if reason, bad := failed[key]; bad {
			res.failures = append(res.failures, guidRemapFailure{
				Blueprint: blueprintName, Label: p.label, PartID: p.id,
				Reason: reason,
			})
			continue
		}
		dst, ok := target[key]
		if !ok {
			cands := byID[p.id]
			if len(cands) == 0 {
				failed[key] = tr("パーツ未所持")
				res.failures = append(res.failures, guidRemapFailure{
					Blueprint: blueprintName, Label: p.label, PartID: p.id,
					Reason: failed[key],
				})
				continue
			}
			found := false
			for _, c := range sortedInstances(cands) {
				if !p.isBP && used[c.guid] {
					continue
				}
				dst, found = c.guid, true
				break
			}
			if !found {
				failed[key] = tr("所持個体不足")
				res.failures = append(res.failures, guidRemapFailure{
					Blueprint: blueprintName, Label: p.label, PartID: p.id,
					Reason: failed[key],
				})
				continue
			}
			target[key] = dst
			if !p.isBP {
				used[dst] = true
			}
		}
		// ブロック内の全出現を置換
		seg := out[p.start:p.end]
		for j := 0; j+16 <= len(seg); j++ {
			if bytes.Equal(seg[j:j+16], p.guid[:]) {
				copy(seg[j:j+16], dst[:])
				j += 15
			}
		}
		res.remapped++
	}
	return res
}

// guidRemapSummary は結果表示用テキスト（成功件数＋失敗一覧）。
func guidRemapSummary(remapped int, failures []guidRemapFailure) string {
	s := fmt.Sprintf(tr("GUID張り替え: 成功%d件、失敗%d件"), remapped, len(failures))
	// 失敗は部位順に安定表示
	sort.SliceStable(failures, func(a, b int) bool {
		if failures[a].Blueprint != failures[b].Blueprint {
			return failures[a].Blueprint < failures[b].Blueprint
		}
		return failures[a].Label < failures[b].Label
	})
	for _, f := range failures {
		s += fmt.Sprintf(tr("\n・%s %s %s（%s）"), f.Blueprint, f.Label, partDisplayName(f.PartID), f.Reason)
	}
	return s
}
