package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// ---- 現在の機体（v1.0.16） ----
// セーブ先頭（設計図セクションより前）に現在の機体データがある。
// 構造（2026-12-22 サンプルで確認）:
//   .../Script/GB4.Gb4SaveGame\0 ... 07 00 00 00 [ガンプラ本体]
//   [05 00 00 00 None\0][20 01 00 00 00][07 00 00 00 プレイヤー名]
//   [機体名FString][サムネイル圧縮サイズ][zstdサムネイル 300x70 BGRA]
// ガンプラ本体は設計図ボディと同形式で、設計図側は先頭に20バイトの
// ヘッダ（01 + float×4、定数）が付き、末尾が ...ff ff 00 20 で終わる。
// 現在の機体側は末尾が ...ff ff 00 の後に上記トレーラーが続く。
// 表示・ライブラリ保存のみ。現在の機体の編集・セーブ書き戻しはしない。

var blueprintBodyHeader = []byte{
	0x01, 0, 0, 0, 0, 0, 0, 0x3f, 0, 0, 0, 0x3f, 0, 0, 0x80, 0x3f, 0, 0, 0x80, 0x3f,
}

// 現在の機体のサムネイル（zstdフレーム）を探す。
// 設計図セクションより前で、直前4バイトのサイズで展開して
// ちょうど 300x70x4=84000 バイトになるフレームがサムネイル
// （デカールのzstdデータは展開サイズが異なるため区別できる）。
func findCurrentThumb(data []byte, limit int) (start, size int) {
	pos := 0
	for {
		idx := bytes.Index(data[pos:limit], zstdMagic)
		if idx < 0 {
			return -1, 0
		}
		pos += idx
		if pos >= 4 {
			sz := i32(data, pos-4)
			if sz > 0 && pos+sz <= len(data) {
				if raw, err := zstdDecoder.DecodeAll(data[pos:pos+sz], nil); err == nil &&
					len(raw) == thumbW*thumbH*4 {
					return pos, sz
				}
			}
		}
		pos++
	}
}

// サムネイルサイズフィールドの直前にある機体名FStringを読む。
// ANSI（正の長さ）とUTF-16LE（負の長さ）の両方に対応し、
// 名前フィールドのバイト長（長さフィールド自体を除く）も返す。
func machineNameBefore(data []byte, thumbStart int) (string, int) {
	end := thumbStart - 4 // サイズフィールドの開始位置＝名前FStringの終端
	for n := 2; n <= 256; n++ {
		start := end - 4 - n
		if start < 0 {
			break
		}
		// ANSI: 長さ=n、UTF-16LE: 長さ=-(n/2)（nは偶数）
		if i32(data, start) != n && !(n%2 == 0 && i32(data, start) == -(n/2)) {
			continue
		}
		if name, nameBytes, ok := fstringName(data, start); ok && start+4+nameBytes == end {
			return name, nameBytes
		}
	}
	return "", 0
}

// 現在の機体を設計図レコード形式に組み立てる（表示・ライブラリ保存用）
func currentMachineRecord(data []byte, name string) ([]byte, string, bool) {
	raw, machineName, _, ok := currentMachineRecordEx(data, name)
	return raw, machineName, ok
}

// currentMachineRecordEx は writable（セーブへ書き戻してよい形か）も返す。
// モーション直前のスキル名FStringを除去できた場合だけ writable=true。
// モーション無し・除去位置が曖昧な場合は本体を推測で直さず
// writable=false のまま組み立てる（ライブラリ保存は可、書き戻しは
// validateBlueprintRecordForWriteBack で止まる。v1.0.36）。
func currentMachineRecordEx(data []byte, name string) ([]byte, string, bool, bool) {
	sec, diag, err := locateSectionDiag(data)
	if err != nil {
		logErrorf("現在の機体: セクション検出失敗のため読めません %s err=%v", diag, err)
		return nil, "", false, false
	}
	limit := sec.CountOff - 4
	if limit <= 0 || limit > len(data) {
		limit = len(data)
	}
	thumbStart, thumbSize := findCurrentThumb(data, limit)
	if thumbStart < 0 {
		logErrorf("現在の機体: サムネイルが見つかりません limit=%d", limit)
		return nil, "", false, false
	}
	machineName, machineNameBytes := machineNameBefore(data, thumbStart)
	if name == "" {
		name = machineName
	}
	if name == "" {
		name = tr("現在の機体")
	}
	// ガンプラ本体の開始: Gb4SaveGame の後、最初のパーツIDの8バイト前
	// （[02 00 00 00][ID長][ID...] の先頭）
	gunplaStart := -1
	searchFrom := 0
	if i := bytes.Index(data, []byte("/Script/GB4.Gb4SaveGame")); i >= 0 {
		searchFrom = i
	}
	for _, loc := range partIDMatches(data[searchFrom:limit]) {
		idStart := searchFrom + loc[0]
		id := string(data[idStart : searchFrom+loc[1]])
		if idStart >= 8 && i32(data, idStart-4) == len(id)+1 && i32(data, idStart-8) == 2 {
			gunplaStart = idStart - 8
			break
		}
	}
	if gunplaStart < 0 || gunplaStart >= thumbStart {
		logErrorf("現在の機体: 本体開始位置が見つかりません gunplaStart=%d thumbStart=%d", gunplaStart, thumbStart)
		return nil, "", false, false
	}
	// ガンプラ本体の終端: motion_ 文字列の後の
	// [01 00 00 00][37 00 00 00][00 00 ff ff 00] まで
	gunplaEnd := -1
	if mi := bytes.Index(data[gunplaStart:thumbStart], []byte("motion_")); mi >= 0 {
		motionStart := gunplaStart + mi
		if z := bytes.IndexByte(data[motionStart:thumbStart], 0); z >= 0 {
			end := motionStart + z + 1 + 13
			if end <= thumbStart {
				gunplaEnd = end
			}
		}
	}
	if gunplaEnd < 0 {
		// フォールバック: 機体名・プレイヤー名等のトレーラーを除いた範囲
		gunplaEnd = thumbStart - 4
		if machineName != "" {
			gunplaEnd -= 4 + machineNameBytes
		}
		if gunplaEnd <= gunplaStart {
			return nil, "", false, false
		}
	}
	// モーション直前のスキル名FStringを除去して正規形にする（v1.0.36）。
	// フォールバック経路（モーション無し）は尾部が正規形にならないため
	// writable=false になる。
	normalized, writable := normalizeCurrentMachineBody(data[gunplaStart:gunplaEnd])
	// 設計図レコードを組み立てる
	var out bytes.Buffer
	binary.Write(&out, binary.LittleEndian, int32(7))
	writeFString(&out, name)
	binary.Write(&out, binary.LittleEndian, int32(0)) // スロット番号
	ticks := time.Now().Unix()*10000000 + 621355968000000000
	binary.Write(&out, binary.LittleEndian, ticks)
	binary.Write(&out, binary.LittleEndian, int32(thumbSize))
	out.Write(data[thumbStart : thumbStart+thumbSize])
	out.Write(blueprintBodyHeader)
	out.Write(normalized)
	out.WriteByte(0x20) // 設計図ボディの末尾バイト
	raw := out.Bytes()
	if _, ok := parseHeader(raw, 0, -1); !ok {
		logErrorf("現在の機体: 組み立てたレコードのヘッダ検証失敗 name=%q size=%d", name, len(raw))
		return nil, "", false, false
	}
	logInfof("現在の機体読込成功 name=%q size=%d 書き戻し可=%v", name, len(raw), writable)
	return raw, machineName, writable, true
}

// 現在の機体の表示用Entry（編集フィールドは付けない＝表示のみ）
func currentMachineEntry(path string) *Entry {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	raw, machineName, writable, ok := currentMachineRecordEx(data, "")
	if !ok {
		return nil
	}
	name := machineName
	if name == "" {
		name = tr("現在の機体")
	}
	saved := ""
	if st, err := os.Stat(path); err == nil {
		saved = st.ModTime().Format("2006/01/02 15:04")
	}
	e := &Entry{Name: name, Saved: saved, Size: len(raw)}
	if !writable {
		e.Warning = currentMachineWarning()
	}
	applyDetail(e, raw, false)
	return e
}

// 現在の機体をライブラリに設計図として保存する（セーブ自体は変更しない）。
// 書き戻し不可の形でも保存自体は行い、warning で理由を返す（v1.0.36）。
func (l Library) saveCurrentMachine(savePath, name string) (string, string, error) {
	data, err := os.ReadFile(savePath)
	if err != nil {
		return "", "", err
	}
	raw, machineName, writable, ok := currentMachineRecordEx(data, strings.TrimSpace(name))
	if !ok {
		return "", "", fmt.Errorf(tr("現在の機体データが読み取れませんでした"))
	}
	warning := ""
	if !writable {
		warning = currentMachineWarning()
	}
	finalName, _, _ := fstringName(raw, 4)
	_ = machineName
	if err := os.MkdirAll(l.Folder, 0o755); err != nil {
		return "", "", err
	}
	path := filepath.Join(l.Folder, normalizedHash(raw)+".gb4bp")
	if _, err := os.Stat(path); err == nil {
		// 同じ内容が既にライブラリにある。出自だけ記録する。
		if err := writeOriginSidecar(path, writable); err != nil {
			return "", "", err
		}
		return finalName, warning, nil
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return "", "", err
	}
	if err := writeOriginSidecar(path, writable); err != nil {
		return "", "", err
	}
	clearDeletedLibraryFile(l.Folder, filepath.Base(path))
	// 再パース検証
	check, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	if n, _, ok := fstringName(check, 4); !ok || n != finalName {
		return "", "", fmt.Errorf(tr("保存後の検証に失敗しました"))
	}
	extractDetail(check)
	return finalName, warning, nil
}

// ---- デカール（判明分のみ表示・編集） ----
// 構造（2026-12-22 サンプルで確認）:
//   /Game/Model/Decal/DECAL_xxxx.DECAL_xxxx
//   /Engine/EngineMaterials/FlatNormal.FlatNormal\0
//   [00 00 00 00][1.0f][質感上書き?][03 00 00 00]
//   色スロット×3（各20バイト）: [B,G,R,A][エミッシブf][0][メタリックf][ラフネスf]
// 色はBGR順、濃度はAバイト（FF=100、7F=50）。
// 色変更は3スロット全てに、濃度変更は先頭スロットのみに記録されていた。
// 位置・回転・スケール・DEPTH・エミッシブ・メタリック・ラフネス・
// 質感上書きは投影データ等に焼き込まれており未確認のため表示・編集しない。
// デフォルトのままのデカールはセーブに記録されない（追加・変更分のみ）。

// デカールとコーションマークは同じ色スロット構造を持つ
var decalPathRe = regexp.MustCompile(`/Game/Model/(?:Decal/(DECAL_[0-9]+)|CautionMark/(Ctn_[A-Za-z0-9_]+))`)

type decalSlot struct {
	tex      string
	kind     string // デカール / コーションマーク
	part     string // 所属パーツの表示ラベル（頭（HEAD）等）
	tab      string // 所属パーツのタブ名
	slotOffs []int  // 色スロット3つのオフセット
}

// オフセットが属するパーツの表示ラベルとタブ名を返す
func partLabelAt(raw []byte, off int) (string, string) {
	return partLabelIn(partBlocks(raw), bpBlocks(raw), off)
}

// ブロック一覧は呼び出し側で1回だけ作る（デカールごとに再計算すると
// 大きいセーブで数十秒かかるため。v1.0.29）
func partLabelIn(blocks []partBlock, bps []bpBlock, off int) (string, string) {
	label, tab := "", ""
	for _, b := range blocks {
		if off >= b.start && off < b.end {
			return b.label, b.tab
		}
	}
	for _, bp := range bps {
		if off >= bp.start && off < bp.start+2200 {
			// ラベルはタブ内表示用に「BP1 パーツ名」、タブ名は BP1 のみ
			label, tab = bp.tab+" "+bp.name, bp.tab
		}
	}
	return label, tab
}

func decalSlots(raw []byte) []decalSlot {
	blocks := partBlocks(raw)
	bps := bpBlocks(raw)
	var out []decalSlot
	for _, m := range decalPathRe.FindAllSubmatchIndex(raw, -1) {
		tex, kind := "", tr("デカール")
		if m[2] >= 0 {
			tex = string(raw[m[2]:m[3]])
		} else {
			tex = string(raw[m[4]:m[5]])
			kind = tr("コーションマーク")
		}
		fi := bytes.Index(raw[m[0]:], []byte("FlatNormal.FlatNormal"))
		if fi < 0 {
			continue
		}
		// FlatNormal.FlatNormal\0 の後: [00 00 00 00][1.0f][?][03 00 00 00][スロット...]
		base := m[0] + fi + len("FlatNormal.FlatNormal") + 1 + 4 + 4 + 4 + 4
		if base+60 > len(raw) {
			continue
		}
		if i32(raw, base-4) != 3 {
			continue
		}
		part, tab := partLabelIn(blocks, bps, m[0])
		out = append(out, decalSlot{tex: tex, kind: kind, part: part, tab: tab,
			slotOffs: []int{base, base + 20, base + 40}})
	}
	return out
}

func decalDisplay(raw []byte) []string {
	slots := decalSlots(raw)
	if len(slots) == 0 {
		return nil
	}
	var lines []string
	counts := map[string]int{}
	for _, d := range slots {
		off := d.slotOffs[0]
		key := d.part + d.kind
		counts[key]++
		// [B,G,R,A]。所属パーツ名を先頭に付け、UIでそのパーツのタブに入る
		prefix := ""
		if d.part != "" {
			prefix = d.part + " "
		}
		lines = append(lines, fmt.Sprintf(tr("%s%s%d %s ／ 色 #%02X%02X%02X ／ 濃度%d"),
			prefix, d.kind, counts[key], d.tex, raw[off+2], raw[off+1], raw[off],
			int(float64(raw[off+3])/255*100+0.5)))
	}
	lines = append(lines, tr("※位置・回転・スケール・DEPTH・エミッシブ・メタリック・ラフネス・質感上書きは未確認のため表示・編集できません。デフォルトのままのデカールはセーブに記録されないため表示されません（追加・変更した分のみ表示されます）。"))
	return lines
}
