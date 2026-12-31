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
// メイン／武器: [GUID][00×4][GUID][00×4?]…[種別 i32][ID長 i32] 次ブロックID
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
	// メイン／武器: [GUID][00×4][GUID] 反復を探す。BPが無い設計図では
	// 最後の武器ブロック後ろに末尾参照が続くため、探索範囲を制限し、
	// ゼロ埋め領域の誤検出を避けるため非ゼロバイト数で判定する。
	hi := end
	if hi > start+6000 {
		hi = start + 6000
	}
	var found [16]byte
	ok := false
	for p := start + 500; p+36 <= hi; p++ {
		if bytes.Equal(raw[p+16:p+20], make([]byte, 4)) &&
			bytes.Equal(raw[p:p+16], raw[p+20:p+36]) {
			nz := 0
			for _, c := range raw[p : p+16] {
				if c != 0 {
					nz++
				}
			}
			if nz >= 8 {
				copy(found[:], raw[p:p+16])
				ok = true
				// ブロック末尾側の出現（最終GUID）を優先するため走査を続けるが、
				// 次ブロック手前400バイトより先は末尾参照の可能性がある。
				if p+36 >= end-400 {
					break
				}
			}
		}
	}
	if ok {
		return found, true
	}
	// 反復が無い場合（スキル未紐付け等）: 次ブロックID直前は
	// [GUID][00×4][種別][ID長] または [GUID][種別][ID長]。
	if end-28 >= start && bytes.Equal(raw[end-12:end-8], make([]byte, 4)) {
		var g [16]byte
		copy(g[:], raw[end-28:end-12])
		return g, true
	}
	if end-24 >= start {
		var g [16]byte
		copy(g[:], raw[end-24:end-8])
		return g, true
	}
	return zeroGUID, false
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

// analyzeGUIDMismatch は書き戻し前の不一致件数を数える（変換しない）。
func analyzeGUIDMismatch(raw []byte, byID map[string][]invInstance) int {
	n := 0
	for _, p := range blueprintGUIDParts(raw) {
		if !guidMatchesPart(p, byID) {
			n++
		}
	}
	return n
}

// remapBlueprintGUIDs は不一致GUIDを同一パーツIDの所持個体へ張り替える。
// 同一外国GUIDが複数ブロックで共有される場合は同じ張り替え先へ寄せる。
// ブロック内のGUID全出現（スキル項目＋最終GUID）を置換し、ゼロGUIDは
// そのまま。未所持パーツは失敗として記録し、そのまま残す。
func remapBlueprintGUIDs(raw []byte, blueprintName string,
	byID map[string][]invInstance, owned map[[16]byte]bool) guidRemapResult {
	out := make([]byte, len(raw))
	copy(out, raw)
	res := guidRemapResult{raw: out}
	// 外国GUID+パーツID → 張り替え先（同一ID間の共有参照を保持。
	// 同じ外国GUIDでもIDが違えば別個体へ張り替える）
	type guidKey struct {
		guid [16]byte
		id   string
	}
	target := map[guidKey][16]byte{}
	failed := map[guidKey]bool{}
	for _, p := range blueprintGUIDParts(raw) {
		if guidMatchesPart(p, byID) {
			continue
		}
		res.mismatch++
		key := guidKey{p.guid, p.id}
		if failed[key] {
			res.failures = append(res.failures, guidRemapFailure{
				Blueprint: blueprintName, Label: p.label, PartID: p.id,
				Reason: tr("パーツ未所持"),
			})
			continue
		}
		dst, ok := target[key]
		if !ok {
			cands := byID[p.id]
			if len(cands) == 0 {
				failed[key] = true
				res.failures = append(res.failures, guidRemapFailure{
					Blueprint: blueprintName, Label: p.label, PartID: p.id,
					Reason: tr("パーツ未所持"),
				})
				continue
			}
			dst = chooseInstance(cands).guid
			target[key] = dst
		}
		// ブロック内の全出現を置換
		seg := out[p.start:p.end]
		for i := 0; i+16 <= len(seg); i++ {
			if bytes.Equal(seg[i:i+16], p.guid[:]) {
				copy(seg[i:i+16], dst[:])
				i += 15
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
