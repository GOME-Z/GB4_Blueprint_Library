// ガンブレ4 設計図ライブラリ切替ツール（単一exe版）
//
// ゲーム内では設計図は50件までしか表示されません。このツールはセーブ内の
// 設計図を外部ライブラリに保管し、選んだ最大50件をセーブへ書き戻します。
// 起動するとブラウザでUIが開きます。Python等は不要です。
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/klauspost/compress/zstd"
)

var zstdMagic = []byte{0x28, 0xb5, 0x2f, 0xfd}

// 色セクション開始署名。色バイト（8〜10バイト目）はセーブにより
// 白（ff ff ff）とは限らないためワイルドカードとして扱う。
var nextSectionSig = []byte{0x3c, 0, 0, 0, 1, 0, 0, 0, 0xff, 0xff, 0xff, 0x64, 1, 0, 0, 0}

func matchNextSectionSig(data []byte, pos int) bool {
	if pos < 0 || pos+len(nextSectionSig) > len(data) {
		return false
	}
	for i, b := range nextSectionSig {
		if i >= 8 && i <= 10 {
			continue // 色バイトは任意
		}
		if data[pos+i] != b {
			return false
		}
	}
	return true
}

func findNextSectionSig(data []byte, start int) int {
	for pos := start; pos+len(nextSectionSig) <= len(data); {
		idx := bytes.Index(data[pos:], nextSectionSig[:8])
		if idx < 0 {
			return -1
		}
		pos += idx
		if matchNextSectionSig(data, pos) {
			return pos
		}
		pos++
	}
	return -1
}

const (
	ticksMin  = 637000000000000000
	ticksMax  = 660000000000000000
	maxActive = 50
	thumbW    = 300
	thumbH    = 70
)

type Record struct {
	Start, End int
	Name       string
	Index      int
	Ticks      int64
}

type Section struct {
	CountOff   int
	Records    []Record
	SectionEnd int
}

func i32(b []byte, off int) int {
	return int(int32(binary.LittleEndian.Uint32(b[off:])))
}
func i64(b []byte, off int) int64 {
	return int64(binary.LittleEndian.Uint64(b[off:]))
}

// FString の名前とバイト長を返す（UTF-8 / UTF-16 両対応）
func fstringName(data []byte, pos int) (string, int, bool) {
	if pos < 0 || pos+4 > len(data) {
		return "", 0, false
	}
	n := i32(data, pos)
	if n > 0 {
		if n > 128 || pos+4+n > len(data) || data[pos+4+n-1] != 0 {
			return "", 0, false
		}
		name := string(data[pos+4 : pos+4+n-1])
		if !utf8.ValidString(name) || name == "" {
			return "", 0, false
		}
		return name, n, true
	}
	if n < 0 {
		chars := -n
		if chars > 128 || pos+4+chars*2 > len(data) {
			return "", 0, false
		}
		u := make([]uint16, chars-1)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(data[pos+4+i*2:])
		}
		name := string(utf16.Decode(u))
		if name == "" {
			return "", 0, false
		}
		return name, chars * 2, true
	}
	return "", 0, false
}

// FStringを書く。UEのFStringは正の長さ=ANSI（UTF-8ではない）、
// 負の長さ=UTF-16LE。非ASCIIを含む名前をUTF-8のまま正の長さで書くと
// ゲーム内で「????」になるため、非ASCIIは必ずUTF-16LE（負長）で書く。
// 純ASCII名はゲーム本来の形式通りANSI（正の長さ）で書く。
func writeFString(out *bytes.Buffer, name string) {
	ascii := true
	for _, r := range name {
		if r > 0x7f {
			ascii = false
			break
		}
	}
	if ascii {
		binary.Write(out, binary.LittleEndian, int32(len(name)+1))
		out.WriteString(name)
		out.WriteByte(0)
		return
	}
	u := utf16.Encode([]rune(name))
	binary.Write(out, binary.LittleEndian, int32(-(len(u) + 1)))
	for _, c := range u {
		binary.Write(out, binary.LittleEndian, c)
	}
	binary.Write(out, binary.LittleEndian, uint16(0))
}

func ticksToStr(ticks int64) string {
	// .NET ticks (100ns since year 1) -> time
	unixTicks := ticks - 621355968000000000
	t := time.Unix(unixTicks/10000000, (unixTicks%10000000)*100).UTC()
	return t.Format("2006/01/02 15:04")
}

func parseHeader(data []byte, pos, expectIndex int) (Record, bool) {
	var r Record
	if pos+30 > len(data) || i32(data, pos) != 7 {
		return r, false
	}
	name, nameBytes, ok := fstringName(data, pos+4)
	if !ok {
		return r, false
	}
	nameEnd := pos + 8 + nameBytes
	if nameEnd+20 > len(data) {
		return r, false
	}
	index := i32(data, nameEnd)
	if expectIndex >= 0 && index != expectIndex {
		return r, false
	}
	if index < 0 || index > 10000 {
		return r, false
	}
	ticks := i64(data, nameEnd+4)
	if ticks < ticksMin || ticks > ticksMax {
		return r, false
	}
	thumbSize := i32(data, nameEnd+12)
	thumbStart := nameEnd + 16
	if thumbSize <= 0 || thumbStart+thumbSize > len(data) {
		return r, false
	}
	if !bytes.Equal(data[thumbStart:thumbStart+4], zstdMagic) {
		return r, false
	}
	return Record{Start: pos, Name: name, Index: index, Ticks: ticks}, true
}

func findNextRecord(data []byte, start, expectIndex int) (Record, bool) {
	pos := start
	for {
		idx := bytes.Index(data[pos:], []byte{7, 0, 0, 0})
		if idx < 0 {
			return Record{}, false
		}
		pos += idx
		if r, ok := parseHeader(data, pos, expectIndex); ok {
			return r, true
		}
		pos++
	}
}

// スロット番号の上限。ゲーム表示上限は50件、セーブには51件まで
// 入ることを確認済みだが、ゲーム内で設計図を削除するとスロット番号は
// 詰め直されず欠番が残る（v1.0.31で実物確認: 7件で番号0,1,2,3,4,7,6）。
// 番号が件数以上になることがあるため、件数ではなくこの上限で検証する。
// 51件＋欠番の余裕を見て99まで許容し、それ以上は誤検出として弾く。
// 名前・日時・zstdサムネイル・次セクション署名の検証は従来通り維持する。
const maxBlueprintIndex = 99

func validBlueprintIndex(index int) bool {
	return index >= 0 && index <= maxBlueprintIndex
}

// 次のレコードを探す。欠番を許容し、未使用のスロット番号だけ受ける。
func findNextRecordAny(data []byte, start int, seen map[int]bool) (Record, bool) {
	pos := start
	for {
		idx := bytes.Index(data[pos:], []byte{7, 0, 0, 0})
		if idx < 0 {
			return Record{}, false
		}
		pos += idx
		if r, ok := parseHeader(data, pos, -1); ok && validBlueprintIndex(r.Index) && !seen[r.Index] {
			return r, true
		}
		pos++
	}
}

// sectionIndexes はスロット番号一覧（表示・ログ用）。
func sectionIndexes(sec Section) []int {
	out := make([]int, len(sec.Records))
	for i, r := range sec.Records {
		out[i] = r.Index
	}
	return out
}

// scanValidRecordHeaders はファイル全体から設計図レコードらしい
// ヘッダ（名前・日時・zstdサムネイル検証済み）を拾う。セクション検出に
// 失敗したときの診断用（ログに番号一覧を残す）。
func scanValidRecordHeaders(data []byte) []Record {
	var out []Record
	pos := 0
	for {
		idx := bytes.Index(data[pos:], []byte{7, 0, 0, 0})
		if idx < 0 {
			return out
		}
		pos += idx
		if r, ok := parseHeader(data, pos, -1); ok && validBlueprintIndex(r.Index) {
			out = append(out, r)
		}
		pos++
	}
}

func locateSection(data []byte) (Section, error) {
	sec, _, err := locateSectionDiag(data)
	return sec, err
}

// locateSectionDiag は設計図セクションを探し、失敗時はどの検証で
// 落ちたか分かる診断文字列も返す（デバッグログ用）。
func locateSectionDiag(data []byte) (Section, string, error) {
	var failures []string
	pos := 0
	for {
		idx := bytes.Index(data[pos:], []byte{2, 0, 0, 0})
		if idx < 0 {
			diag := fmt.Sprintf(tr("セーブサイズ=%d 有効な設計図ヘッダ=%d件"), len(data), 0)
			if hdrs := scanValidRecordHeaders(data); len(hdrs) > 0 {
				indexes := make([]int, len(hdrs))
				for i, h := range hdrs {
					indexes[i] = h.Index
				}
				diag = fmt.Sprintf(tr("セーブサイズ=%d 有効な設計図ヘッダ=%d件 スロット番号(ファイル順)=%v"), len(data), len(hdrs), indexes)
			}
			if len(failures) > 0 {
				diag += tr(" 候補の失敗理由: ") + strings.Join(failures, " / ")
			}
			return Section{}, diag, fmt.Errorf(tr("設計図セクションが見つかりませんでした（セーブ形式が想定と異なる可能性）"))
		}
		pos += idx
		if pos+8 > len(data) {
			return Section{}, fmt.Sprintf(tr("セーブサイズ=%d 末尾で候補が途切れた offset=%d"), len(data), pos), fmt.Errorf(tr("設計図セクションが見つかりませんでした"))
		}
		count := i32(data, pos+4)
		if count >= 0 && count <= 500 {
			recStart := pos + 8
			if count == 0 {
				if matchNextSectionSig(data, recStart) {
					return Section{CountOff: pos + 4, SectionEnd: recStart}, tr("設計図0件"), nil
				}
			} else if hdr, ok := parseHeader(data, recStart, -1); ok {
				if !validBlueprintIndex(hdr.Index) {
					if len(failures) < 5 {
						failures = append(failures, fmt.Sprintf(tr("offset=%d count=%d 先頭スロット番号=%d が上限%d超"), pos, count, hdr.Index, maxBlueprintIndex))
					}
					pos++
					continue
				}
				// レコードはスロット番号順に並んでいるとは限らず、
				// 削除による欠番もある（v1.0.31）。並び順を問わず
				// count件を順に拾い、スロット番号が重複しないこと
				// だけを検証する。表示・操作用に番号順へ並べ替える。
				records := []Record{}
				seen := map[int]bool{}
				cur := hdr
				valid := true
				failReason := ""
				sectionEnd := 0
				for k := 0; k < count; k++ {
					if !validBlueprintIndex(cur.Index) || seen[cur.Index] {
						valid = false
						failReason = fmt.Sprintf(tr("%d件目 スロット番号=%d が範囲外または重複"), k+1, cur.Index)
						break
					}
					seen[cur.Index] = true
					if k+1 < count {
						nxt, ok := findNextRecordAny(data, cur.Start+30, seen)
						if !ok {
							valid = false
							failReason = fmt.Sprintf(tr("%d件目(スロット%d)の次レコードが見つからない count=%d"), k+1, cur.Index, count)
							break
						}
						cur.End = nxt.Start
						records = append(records, cur)
						cur = nxt
					} else {
						end := findNextSectionSig(data, cur.Start+30)
						if end < 0 {
							valid = false
							failReason = fmt.Sprintf(tr("最終レコード(スロット%d)の後に次セクション署名が見つからない count=%d"), cur.Index, count)
							break
						}
						sectionEnd = end
						cur.End = sectionEnd
						records = append(records, cur)
					}
				}
				if valid && len(seen) == count {
					sort.Slice(records, func(a, b int) bool {
						return records[a].Index < records[b].Index
					})
					sec := Section{CountOff: pos + 4, Records: records, SectionEnd: sectionEnd}
					return sec, fmt.Sprintf(tr("設計図%d件 スロット番号=%v"), len(records), sectionIndexes(sec)), nil
				}
				if len(failures) < 5 && failReason != "" {
					failures = append(failures, fmt.Sprintf("offset=%d count=%d %s", pos, count, failReason))
				}
			}
		}
		pos++
	}
}

func normalizedHash(raw []byte) string {
	b := make([]byte, len(raw))
	copy(b, raw)
	_, nameBytes, _ := fstringName(b, 4)
	binary.LittleEndian.PutUint32(b[8+nameBytes:], 0)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:16]
}

func reindexRecord(raw []byte, newIndex int) []byte {
	b := make([]byte, len(raw))
	copy(b, raw)
	_, nameBytes, _ := fstringName(b, 4)
	binary.LittleEndian.PutUint32(b[8+nameBytes:], uint32(newIndex))
	return b
}

type Entry struct {
	File       string      `json:"file"`
	Name       string      `json:"name"`
	Saved      string      `json:"saved"`
	Ticks      int64       `json:"-"`
	Size       int         `json:"size"`
	Added      int64       `json:"added"`
	Thumb      string      `json:"thumb,omitempty"` // data URI
	Parts      []string    `json:"parts,omitempty"`
	Mats       []string    `json:"mats,omitempty"`
	Colors     []string    `json:"colors,omitempty"`
	Paint      []string    `json:"paint,omitempty"`
	Parts2     []string    `json:"partPaint,omitempty"`
	BPPaint    []string    `json:"bpPaint,omitempty"`
	Weather    []string    `json:"weather,omitempty"`
	Decal      []string    `json:"decal,omitempty"`
	Flags      string      `json:"flags,omitempty"`
	Warning    string      `json:"warning,omitempty"` // 書き戻し不可の理由（v1.0.36）
	EditFields []EditField `json:"editFields,omitempty"`
}

type Library struct{ Folder string }

func (l Library) entries(withThumb bool) ([]Entry, error) {
	if err := os.MkdirAll(l.Folder, 0o755); err != nil {
		return nil, err
	}
	files, err := filepath.Glob(filepath.Join(l.Folder, "*.gb4bp"))
	if err != nil {
		return nil, err
	}
	slots := make([]*Entry, len(files))
	parallelFor(len(files), func(idx int) {
		p := files[idx]
		raw, err := os.ReadFile(p)
		if err != nil || len(raw) < 30 {
			return
		}
		name, nameBytes, ok := fstringName(raw, 4)
		if !ok || 8+nameBytes+16 > len(raw) {
			return
		}
		ticks := i64(raw, 8+nameBytes+4)
		e := Entry{File: filepath.Base(p), Name: name, Saved: ticksToStr(ticks),
			Ticks: ticks, Size: len(raw)}
		if st, err := os.Stat(p); err == nil {
			e.Added = st.ModTime().Unix()
		}
		if err := validateBlueprintRecordForWriteBack(raw); err != nil ||
			originBlocksWriteBack(p) {
			e.Warning = tr("書き戻し不可（現在の機体由来の旧ファイルの可能性）")
		}
		applyDetail(&e, raw, true)
		if !withThumb {
			e.Thumb = ""
		}
		slots[idx] = &e
	})
	var out []Entry
	for _, e := range slots {
		if e != nil {
			out = append(out, *e)
		}
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Ticks != out[b].Ticks {
			return out[a].Ticks < out[b].Ticks
		}
		return out[a].Name < out[b].Name
	})
	if out == nil {
		out = []Entry{}
	}
	return out, nil
}

func (l Library) importFromSave(savePath string) (added, skipped []string, err error) {
	data, err := os.ReadFile(savePath)
	if err != nil {
		logErrorf("セーブから取り込み: 読込失敗 path=%s err=%v", savePath, err)
		return nil, nil, err
	}
	sec, diag, err := locateSectionDiag(data)
	if err != nil {
		logErrorf("セーブから取り込み: セクション検出失敗 path=%s %s err=%v", savePath, diag, err)
		return nil, nil, err
	}
	logInfof("セーブから取り込み開始: path=%s %s", savePath, diag)
	if err := os.MkdirAll(l.Folder, 0o755); err != nil {
		return nil, nil, err
	}
	for _, rec := range sec.Records {
		raw := data[rec.Start:rec.End]
		path := filepath.Join(l.Folder, normalizedHash(raw)+".gb4bp")
		if _, err := os.Stat(path); err == nil {
			skipped = append(skipped, rec.Name)
			continue
		}
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			return added, skipped, err
		}
		clearDeletedLibraryFile(l.Folder, filepath.Base(path))
		added = append(added, rec.Name)
	}
	logInfof("セーブから取り込み完了: 新規%d件 %q 重複スキップ%d件", len(added), added, len(skipped))
	return added, skipped, nil
}

// freeBlueprintIndexes は既存スロット番号と衝突しない空き番号を
// 小さい順に n 個返す（欠番があればそこを先に使う。v1.0.31）。
func freeBlueprintIndexes(sec Section, n int) []int {
	used := map[int]bool{}
	for _, rec := range sec.Records {
		used[rec.Index] = true
	}
	out := []int{}
	for i := 0; len(out) < n; i++ {
		if !used[i] {
			out = append(out, i)
		}
	}
	return out
}

// recordsInFileOrder は表示用に番号順へ並んだレコードを、セーブ内の
// 元の並び順（開始位置順）に戻す。削除・書き戻しで既存レコードの
// 並びを変えないため（v1.0.36。往復でセーブ全体がバイト一致する）。
func recordsInFileOrder(records []Record) []Record {
	out := append([]Record{}, records...)
	sort.Slice(out, func(a, b int) bool { return out[a].Start < out[b].Start })
	return out
}

// buildExportedSave は既存レコードをそのまま（スロット番号保持）残し、
// 新規レコードに空き番号を割り当ててセーブ全体を組み立て、再パースで
// 件数・名前・スロット番号を検証する。
func buildExportedSave(data []byte, sec Section, newRaws [][]byte) ([]byte, []int, error) {
	assigned := freeBlueprintIndexes(sec, len(newRaws))
	var out bytes.Buffer
	out.Write(data[:sec.CountOff])
	binary.Write(&out, binary.LittleEndian, int32(len(sec.Records)+len(newRaws)))
	type expectRec struct {
		name  string
		index int
	}
	var expect []expectRec
	for _, rec := range recordsInFileOrder(sec.Records) {
		expect = append(expect, expectRec{rec.Name, rec.Index})
		out.Write(data[rec.Start:rec.End])
	}
	for i, raw := range newRaws {
		name, _, _ := fstringName(raw, 4)
		expect = append(expect, expectRec{name, assigned[i]})
		out.Write(reindexRecord(raw, assigned[i]))
	}
	out.Write(data[sec.SectionEnd:])
	check, diag, err := locateSectionDiag(out.Bytes())
	if err != nil {
		return nil, nil, fmt.Errorf(tr("検証失敗: %w（%s）"), err, diag)
	}
	if len(check.Records) != len(expect) {
		return nil, nil, fmt.Errorf(tr("検証失敗: 件数不一致（期待%d件 実際%d件）"), len(expect), len(check.Records))
	}
	// check.Records はスロット番号順。期待側も番号順に並べて比べる。
	sort.Slice(expect, func(a, b int) bool { return expect[a].index < expect[b].index })
	for i, r := range check.Records {
		if r.Name != expect[i].name || r.Index != expect[i].index {
			return nil, nil, fmt.Errorf(tr("検証失敗: スロット%d「%s」が一致しません（実際 スロット%d「%s」）"), expect[i].index, expect[i].name, r.Index, r.Name)
		}
	}
	return out.Bytes(), assigned, nil
}

// buildDeletedSave は番号順リストの sortedPos 番目を削除したセーブを
// 組み立てる。残りのスロット番号はゲーム本来の挙動に合わせ詰め直さず
// 保持する（v1.0.31。従来は連番に振り直していたが、欠番のあるセーブが
// ゲームで正常表示される以上、元の番号を変えない方が安全）。
func buildDeletedSave(data []byte, sec Section, sortedPos int) ([]byte, Record, error) {
	if sortedPos < 0 || sortedPos >= len(sec.Records) {
		return nil, Record{}, fmt.Errorf(tr("設計図が見つかりませんでした"))
	}
	removed := sec.Records[sortedPos]
	var out bytes.Buffer
	out.Write(data[:sec.CountOff])
	binary.Write(&out, binary.LittleEndian, int32(len(sec.Records)-1))
	var expect []Record
	for i, rec := range sec.Records {
		if i == sortedPos {
			continue
		}
		expect = append(expect, rec)
	}
	for _, rec := range recordsInFileOrder(expect) {
		out.Write(data[rec.Start:rec.End]) // スロット番号・並び順はそのまま保持
	}
	out.Write(data[sec.SectionEnd:])
	check, diag, err := locateSectionDiag(out.Bytes())
	if err != nil {
		return nil, removed, fmt.Errorf(tr("検証失敗: %w（%s）"), err, diag)
	}
	if len(check.Records) != len(expect) {
		return nil, removed, fmt.Errorf(tr("検証失敗: 件数不一致（期待%d件 実際%d件）"), len(expect), len(check.Records))
	}
	for i, r := range check.Records {
		if r.Name != expect[i].Name || r.Index != expect[i].Index {
			return nil, removed, fmt.Errorf(tr("検証失敗: スロット%d「%s」が一致しません（実際 スロット%d「%s」）"), expect[i].Index, expect[i].Name, r.Index, r.Name)
		}
	}
	return out.Bytes(), removed, nil
}

type exportResult struct {
	Backup       string
	Summary      string // GUID張り替え結果（成功件数＋失敗一覧）
	Mismatch     int    // GUID不一致パーツ総数
	NeedsConfirm bool   // 不一致があり、張り替え可否の確認待ち
}

func (l Library) exportToSave(savePath string, files []string) (backup string, err error) {
	no := false
	res, err := l.exportToSaveGUID(savePath, files, &no)
	return res.Backup, err
}

// exportToSaveGUID は書き戻し本体。guidRemap が nil でGUID不一致がある
// 場合は書き込まず NeedsConfirm を返す（Hsu指定フロー2）。false なら
// そのまま、true なら張り替えて書き戻す。
func (l Library) exportToSaveGUID(savePath string, files []string, guidRemap *bool) (exportResult, error) {
	data, err := os.ReadFile(savePath)
	if err != nil {
		logErrorf("設計図書き戻し: セーブ読込失敗 path=%s err=%v", savePath, err)
		return exportResult{}, err
	}
	sec, diag, err := locateSectionDiag(data)
	if err != nil {
		logErrorf("設計図書き戻し: セクション検出失敗 path=%s %s err=%v", savePath, diag, err)
		return exportResult{}, err
	}
	if len(sec.Records)+len(files) > maxActive {
		err := fmt.Errorf(tr("設計図スロットが足りません（セーブ内%d件＋書き戻し%d件、上限%d件）。先にあと%d件分削除してください"), len(sec.Records), len(files), maxActive, len(sec.Records)+len(files)-maxActive)
		logErrorf("設計図書き戻し: %v", err)
		return exportResult{}, err
	}
	// 書き戻し前に全件検証する。1件でも不正なら全体を止め、
	// セーブには触らない（単体・一括とも。v1.0.36）。
	var newRaws [][]byte
	var names []string
	for _, fn := range files {
		// パストラバーサル防止: ファイル名のみ許可
		raw, err := os.ReadFile(filepath.Join(l.Folder, filepath.Base(fn)))
		if err != nil {
			logErrorf("設計図書き戻し: ライブラリファイル読込失敗 file=%s err=%v", filepath.Base(fn), err)
			return exportResult{}, err
		}
		name, _, ok := fstringName(raw, 4)
		if !ok {
			err := writeBackBlockedError("", fmt.Errorf(tr("ヘッダーまたはサムネイルが壊れています")))
			logErrorf("設計図書き戻し: file=%s %v", filepath.Base(fn), err)
			return exportResult{}, err
		}
		if err := validateBlueprintRecordForWriteBack(raw); err != nil {
			logErrorf("設計図書き戻し: file=%s %v", filepath.Base(fn), err)
			return exportResult{}, err
		}
		if originBlocksWriteBack(filepath.Join(l.Folder, filepath.Base(fn))) {
			err := writeBackBlockedError(name,
				fmt.Errorf(tr("現在の機体から合成された書き戻し不可のファイルです")))
			logErrorf("設計図書き戻し: file=%s %v", filepath.Base(fn), err)
			return exportResult{}, err
		}
		// 旧バージョンで日本語名がUTF-8（正の長さ）で書かれた
		// ライブラリ設計図も、書き戻し時にゲーム形式（UTF-16負長）へ直す。
		// 失敗を握り潰さず全体を止める。
		fixed, err := renameRecord(raw, name)
		if err != nil {
			logErrorf("設計図書き戻し: 名前正規化失敗 file=%s err=%v", filepath.Base(fn), err)
			return exportResult{}, err
		}
		if err := validateBlueprintRecordForWriteBack(fixed); err != nil {
			logErrorf("設計図書き戻し: file=%s %v", filepath.Base(fn), err)
			return exportResult{}, err
		}
		names = append(names, name)
		newRaws = append(newRaws, fixed)
	}
	// パーツGUID一致チェック（v1.0.38、Hsu指定フロー）。
	byID, owned := parseInventory(data)
	mismatch := 0
	for _, raw := range newRaws {
		mismatch += analyzeGUIDMismatch(raw, byID)
	}
	result := exportResult{Mismatch: mismatch}
	if mismatch > 0 && guidRemap == nil {
		// 注意書き＋yes/no確認待ち。まだ書き込まない。
		result.NeedsConfirm = true
		logInfof("設計図書き戻し: GUID不一致%d件、張り替え確認待ち", mismatch)
		return result, nil
	}
	if mismatch > 0 && guidRemap != nil && *guidRemap {
		remapped := 0
		var failures []guidRemapFailure
		for i, raw := range newRaws {
			r := remapBlueprintGUIDs(raw, names[i], byID, owned)
			newRaws[i] = r.raw
			remapped += r.remapped
			failures = append(failures, r.failures...)
		}
		result.Summary = guidRemapSummary(remapped, failures)
		logInfof("設計図書き戻し: GUID張り替え 成功%d件 失敗%d件", remapped, len(failures))
	}
	out, assigned, err := buildExportedSave(data, sec, newRaws)
	if err != nil {
		logErrorf("設計図書き戻し: %v", err)
		return exportResult{}, err
	}
	backup, err := createSaveBackup(l.Folder, data, "設計図書き戻し")
	if err != nil {
		logErrorf("設計図書き戻し: バックアップ失敗 err=%v", err)
		return exportResult{}, err
	}
	if err := writeFileAtomic(savePath, out); err != nil {
		logErrorf("設計図書き戻し: セーブ書込失敗 path=%s err=%v", savePath, err)
		return exportResult{Backup: backup}, err
	}
	logInfof("設計図書き戻し完了: %d件 %q スロット割当=%v セーブ内は%d件 スロット番号=%v バックアップ=%s", len(files), names, assigned, len(sec.Records)+len(files), func() []int {
		all := append(sectionIndexes(sec), assigned...)
		sort.Ints(all)
		return all
	}(), filepath.Base(backup))
	result.Backup = backup
	return result, nil
}

var zstdDecoder, _ = zstd.NewReader(nil)

func thumbnailPNG(rawRecord []byte) []byte {
	_, nameBytes, _ := fstringName(rawRecord, 4)
	thumbOff := 8 + nameBytes + 16
	if thumbOff > len(rawRecord) {
		return nil
	}
	thumbSize := i32(rawRecord, thumbOff-4)
	if thumbSize < 0 || thumbOff+thumbSize > len(rawRecord) {
		return nil
	}
	raw, err := zstdDecoder.DecodeAll(rawRecord[thumbOff:thumbOff+thumbSize], nil)
	if err != nil || len(raw) != thumbW*thumbH*4 {
		return nil
	}
	img := image.NewRGBA(image.Rect(0, 0, thumbW, thumbH))
	for y := 0; y < thumbH; y++ {
		for x := 0; x < thumbW; x++ {
			i := (y*thumbW + x) * 4
			b, g, r, a := uint32(raw[i]), uint32(raw[i+1]), uint32(raw[i+2]), uint32(raw[i+3])
			img.SetRGBA(x, y, color.RGBA{
				uint8((r*a + 24*(255-a)) / 255),
				uint8((g*a + 28*(255-a)) / 255),
				uint8((b*a + 36*(255-a)) / 255), 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil
	}
	return buf.Bytes()
}

// パーツ名は part_names.csv 参照のみ（v1.0.32で内蔵名を廃止）。
// CSV新形式は3列「言語略称,ID,名前」（ja/en/zh-Hant/zh-Hans）。
// 未知の言語コードの行は読み飛ばして集計する（v1.0.35）。
// 旧2列「ID,名前」は ja として扱う。

var partNames = loadPartNames()

// 直近のCSV読込結果（UIに表示して、読めているか一目で分かるようにする）
var csvLoadedFiles []string
var csvLoadedCount int
var csvLoadedCounts = map[string]int{}

// 未知の言語コードで読み飛ばした行（件数と言語コード内訳。名前は記録しない）
var csvSkippedCount int
var csvSkippedByCode = map[string]int{}

// 同一言語・同一IDで名前が異なる重複を後勝ちで上書きした件数
var csvOverwriteDiffCount int

// csvBreakdownString は言語コード別件数を "zh:2 fr:1" 形式にする（ログ用）。
func csvBreakdownString(m map[string]int) string {
	if len(m) == 0 {
		return "-"
	}
	codes := make([]string, 0, len(m))
	for c := range m {
		codes = append(codes, c)
	}
	sort.Strings(codes)
	parts := make([]string, 0, len(codes))
	for _, c := range codes {
		parts = append(parts, fmt.Sprintf("%s:%d", c, m[c]))
	}
	return strings.Join(parts, " ")
}

// loadPartNames は言語別（ja/en/zh-Hant/zh-Hans）のID→名前マップを返す。
// part_names.json は v1.0.32 で読み込みを廃止した（日本語内蔵名の
// 復活防止。ファイル自体は削除しない）。
func loadPartNames() map[string]map[string]string {
	csvLoadedFiles = nil
	csvLoadedCount = 0
	csvLoadedCounts = map[string]int{langJA: 0, langEN: 0, langZHHant: 0, langZHHans: 0}
	csvSkippedCount = 0
	csvSkippedByCode = map[string]int{}
	csvOverwriteDiffCount = 0
	m := map[string]map[string]string{langJA: {}, langEN: {}, langZHHant: {}, langZHHans: {}}
	if exe, err := os.Executable(); err == nil {
		// 外部CSV（ID,名前）も参照する。exe横とライブラリフォルダの両方を見る
		csvPaths := []string{filepath.Join(filepath.Dir(exe), "part_names.csv")}
		if csvFolder != "" {
			if strings.HasSuffix(strings.ToLower(csvFolder), ".csv") {
				// フォルダではなくCSVファイル自体を指定した場合も受け付ける
				csvPaths = append(csvPaths, csvFolder)
			} else {
				csvPaths = append(csvPaths, filepath.Join(csvFolder, "part_names.csv"))
			}
		}
		if la := os.Getenv("LOCALAPPDATA"); la != "" {
			csvPaths = append(csvPaths, filepath.Join(la, "GB4_Blueprint_Library", "library", "part_names.csv"))
		}
		seenPath := map[string]bool{}
		for _, cp := range csvPaths {
			if seenPath[cp] {
				continue
			}
			seenPath[cp] = true
			f, err := os.Open(cp)
			if err != nil {
				continue
			}
			csvLoadedFiles = append(csvLoadedFiles, cp)
			r := csv.NewReader(f)
			r.FieldsPerRecord = -1
			r.TrimLeadingSpace = true
			rows, _ := r.ReadAll()
			f.Close()
			fileCounts := map[string]int{langJA: 0, langEN: 0, langZHHant: 0, langZHHans: 0}
			fileSkipped := map[string]int{}
			fileSkippedCount, fileOverwriteDiff := 0, 0
			for _, row := range rows {
				if len(row) < 2 {
					continue
				}
				lang, id, name := langJA, "", ""
				if len(row) >= 3 {
					// 新形式: 言語略称,ID,名前
					code := strings.TrimSpace(strings.TrimPrefix(row[0], "\ufeff"))
					id = strings.TrimSpace(row[1])
					name = strings.TrimSpace(strings.Join(row[2:], ","))
					if strings.EqualFold(id, "id") || strings.EqualFold(id, "code") {
						continue // ヘッダー行
					}
					parsed, ok := parseCSVLang(code)
					if !ok {
						// 未知の言語コードは読み飛ばす（日本語へ混入させない）。
						// 集計にはコードだけを残し、名前は記録しない。
						if code == "" {
							code = "(empty)"
						}
						if len(code) > 32 {
							code = code[:32]
						}
						code = strings.Map(func(r rune) rune {
							if r < 0x20 || r == 0x7f {
								return -1
							}
							return r
						}, code)
						fileSkipped[code]++
						fileSkippedCount++
						csvSkippedByCode[code]++
						csvSkippedCount++
						continue
					}
					lang = parsed
				} else {
					// 旧形式: ID,名前（jaとして扱う）
					id = strings.TrimSpace(strings.TrimPrefix(row[0], "\ufeff"))
					name = strings.TrimSpace(row[1])
					if strings.EqualFold(id, "id") || strings.EqualFold(id, "code") {
						continue
					}
				}
				if id == "" || name == "" {
					continue
				}
				if prev, exists := m[lang][id]; exists && prev != name {
					// 同一言語・同一IDで名前が異なる重複は後勝ちだが、
					// 黙って上書きせず件数を数える（名前自体は記録しない）。
					fileOverwriteDiff++
					csvOverwriteDiffCount++
				}
				m[lang][id] = name
				csvLoadedCount++
				csvLoadedCounts[lang]++
				fileCounts[lang]++
			}
			// ファイル別・言語別の件数をログに出す（CSVの名前は出さない）。
			logInfof("CSV読込: %s ja=%d en=%d zh-Hant=%d zh-Hans=%d 読み飛ばし=%d(%s) 名前が異なる重複上書き=%d",
				cp, fileCounts[langJA], fileCounts[langEN], fileCounts[langZHHant], fileCounts[langZHHans],
				fileSkippedCount, csvBreakdownString(fileSkipped), fileOverwriteDiff)
		}
	}
	return m
}

var csvFolder = loadCSVFolder()

func configPath() string {
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		return filepath.Join(la, "GB4_Blueprint_Library", "config.json")
	}
	if exe, err := os.Executable(); err == nil {
		return filepath.Join(filepath.Dir(exe), "config.json")
	}
	return "config.json"
}

func loadCSVFolder() string {
	return loadAppConfig().CSVFolder
}

func saveCSVFolder(folder string) error {
	csvFolder = folder
	c := loadAppConfig()
	c.CSVFolder = folder
	return saveAppConfig(c)
}

func partDisplayName(id string) string {
	if name, ok := partNameFor(id); ok {
		return name + "（" + id + "）"
	}
	return id
}

// パーツIDの形式を厳密に限定する。緩い正規表現だとコーションマークの
// テクスチャ名 Ctn_HG_0781_00_oth の中の HG_0781_00_oth をパーツと
// 誤認し、パーツのラベルがずれてタブやウェザリングが漏れる（v1.0.17修正）。
// HF_ はフィギュア系パーツ（例: HF_0043/HF_0044 の腕）。欠けていると
// メイン6件判定に失敗し、シェア取り込みが「パーツ情報が不足」で弾かれる
// （最長設計図「立っちゃったニャオハ」で実測、2 Jan 2027）。
var partIDRe = regexp.MustCompile(`(?:HG|MG|SD|HF|PT|DP|SK|MT)_[0-9]{4}|Eq(?:HG|MG|SD)_(?:Lrw|Crw|Shd)[0-9]{3}L?|BpHG_[A-Za-z]{3}[0-9]{3}L?`)

// パーツIDの出現位置。Ctn_HG_0781_00_oth のようなテクスチャ名の中の
// ID断片（直前が英数字やアンダースコア）はパーツではないので除く。
func partIDMatches(raw []byte) [][]int {
	var out [][]int
	for _, loc := range partIDRe.FindAllIndex(raw, -1) {
		if loc[0] > 0 {
			c := raw[loc[0]-1]
			if c == '_' || (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
				continue
			}
		}
		// 直後が英数字やアンダースコアなら、より長い文字列の一部。
		// 例: デカール関節名 HG_6060_J_bodyExtra_180 の HG_6060 を
		// パーツと誤認するとメイン枠がずれて実パーツが漏れる
		// （おにプリン、31 Dec 2026）。正規IDはFString終端で終わる。
		if loc[1] < len(raw) {
			c := raw[loc[1]]
			if c == '_' || (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
				continue
			}
		}
		out = append(out, loc)
	}
	return out
}

// メインパーツ／武器のブロック（出現順。同一IDの重複も別ブロックとして扱う）
// 構造: メイン6件 → 射撃×2 → 近接×2 → 盾 → ビルダーズパーツ → 末尾参照
// ビルダーズパーツ以降のIDは末尾参照（スキル等）なので含めない。
type partBlock struct {
	start, end int
	id         string
	label      string // 表示ラベル（頭（HEAD） HG_0781 等）
	editLabel  string // 編集フィールド用ラベル（頭／射撃武器2 等）
	tab        string // タブ名（頭／胴体／…／射撃武器／近接武器／盾）
	mainIdx    int    // メインパーツの番号 0..5、武器は -1
}

func partBlocks(raw []byte) []partBlock {
	mainLabels := []string{tr("頭（HEAD）"), tr("胴体（BODY）"), tr("右腕（RIGHT ARM）"), tr("左腕（LEFT ARM）"), tr("脚（LEGS）"), tr("バックパック（BACKPACK）")}
	var out []partBlock
	mainCount := 0
	weaponCount := map[string]int{}
	matches := partIDMatches(raw)
	for _, loc := range matches {
		id := string(raw[loc[0]:loc[1]])
		if strings.HasPrefix(id, "BpHG_") {
			if validPaintSlot(raw, loc[0]+len(id)+6) {
				break // ビルダーズパーツ開始。以降は末尾参照
			}
			continue
		}
		isWeapon := strings.HasPrefix(id, "Eq")
		if !isWeapon && mainCount >= 6 {
			continue
		}
		b := partBlock{start: loc[0], end: len(raw), id: id, mainIdx: -1}
		if isWeapon {
			kind := tr("射撃武器")
			if strings.Contains(id, "_Crw") {
				kind = tr("近接武器")
			} else if strings.Contains(id, "_Shd") {
				kind = tr("盾")
			}
			weaponCount[kind]++
			b.tab = kind
			b.editLabel = kind
			b.label = kind + " " + partDisplayName(id)
			if weaponCount[kind] > 1 {
				b.label += fmt.Sprintf("（%d）", weaponCount[kind])
				b.editLabel = fmt.Sprintf("%s%d", kind, weaponCount[kind])
			}
		} else {
			b.mainIdx = mainCount
			b.tab = []string{tr("頭"), tr("胴体"), tr("右腕"), tr("左腕"), tr("脚"), tr("バックパック")}[mainCount]
			b.editLabel = b.tab
			b.label = mainLabels[mainCount] + " " + partDisplayName(id)
			mainCount++
		}
		out = append(out, b)
	}
	for i := range out {
		if i+1 < len(out) {
			out[i].end = out[i+1].start
		} else {
			// 最後の武器ブロックは最初のBP開始まで
			for _, loc := range matches {
				id := string(raw[loc[0]:loc[1]])
				if strings.HasPrefix(id, "BpHG_") && loc[0] > out[i].start {
					out[i].end = loc[0]
					break
				}
			}
		}
	}
	return out
}

var matRe = regexp.MustCompile(`/Game/[A-Za-z0-9_/\.]+|/Engine/[A-Za-z0-9_/\.]+`)

func emissiveApprox(em float64) float64 {
	return emissiveGame(em)
}

func patternInfo(seg []byte) string {
	ni := bytes.Index(seg, []byte("_nor\x00"))
	if ni < 0 {
		return ""
	}
	// テクスチャ名
	ci := bytes.Index(seg, []byte("Pattern"))
	if ci < 0 {
		return ""
	}
	tex := ""
	if ci >= 0 {
		e := ci
		for e < len(seg) && seg[e] != 0 && seg[e] != '.' {
			e++
		}
		tex = string(seg[ci:e])
	}
	base := ni + 9 // ノーマル強度 float の位置
	if base+96 > len(seg) {
		return ""
	}
	f32 := func(o int) float64 {
		return float64(math.Float32frombits(binary.LittleEndian.Uint32(seg[o:])))
	}
	normal := f32(base)
	cols := base + 4
	var parts []string
	for k := 0; k < 3; k++ {
		o := cols + k*4
		rough := f32(cols + 12 + k*8)
		override := seg[cols+16+k*8]
		em := f32(cols + 60 + k*4)
		parts = append(parts, fmt.Sprintf("#%02X%02X%02X,%d,%.0f,%d,%d",
			seg[o], seg[o+1], seg[o+2], seg[o+3], emissiveGame(em), override, int(rough*100+0.5)))
	}
	angle := f32(cols + 72)
	tileX := f32(cols + 76)
	tileY := f32(cols + 80)
	posX := f32(cols + 84)
	posY := f32(cols + 88)
	tile := func(v float64) float64 {
		// 実測: 内部値 = 0.08 + 0.046 × 設定値（正確な直線）
		return tilingGame(v)
	}
	return fmt.Sprintf("%s;%.0f;%.0f;%.0f;%.0f;%.0f;%.0f~%s",
		tex, angle*100, normal*100, posX*100, posY*100, tile(tileX), tile(tileY),
		strings.Join(parts, ";"))
}

// セーブ内の装着位置コード→位置ID（サンプルで確認できた25件のみ）
var attachCodeIDs = map[int]string{
	1: "Head_1_C", 2: "Head_2_R", 3: "Head_2_L", 5: "Head_3_C",
	6: "Body_1_C", 7: "Body_2_R", 8: "Body_2_L",
	9: "Arm_1_R", 10: "Arm_1_L", 11: "Arm_2_R", 12: "Arm_2_L", 13: "Arm_3_R", 14: "Arm_3_L",
	25: "Leg_1_C", 29: "Leg_2_R", 30: "Leg_2_L", 31: "Leg_3_R", 32: "Leg_3_L",
	35: "Leg_5_R", 36: "Leg_5_L", 37: "Leg_6_R", 38: "Leg_6_L", 39: "Leg_7_R", 40: "Leg_7_L",
	41: "Backpack_1_C", 43: "Backpack_2_R", 44: "Backpack_2_L",
}

func attachName(code int) string {
	if name, ok := partNameFor(fmt.Sprintf("ATTACH_%d", code)); ok {
		return name
	}
	if id, ok := attachCodeIDs[code]; ok {
		// CSVに位置ID（Head_1_C等）で登録があればそれを使う。
		// 内蔵名は v1.0.32 で廃止。行がなければ位置IDを表示する。
		if name, ok := partNameFor(id); ok {
			return name
		}
		return id
	}
	return fmt.Sprintf(tr("位置コード%d"), code)
}

// bpAttachOffset はBPブロック内の装着位置バイト位置を返す。
// ブロック長はパターン／デカール等の有無で変わるため固定オフセット
// （旧: start+1575+len(id)）ではずれる（6枠目BP1〜5で位置コード204/0
// と誤表示、31 Dec 2026）。ブロック内の "None" FString（長さ5）を
// アンカーにし、その17バイト後が装着位置、直後に7 floats、
// 29バイト後に個体GUIDが続く。実サンプル全BPで次ブロック開始-61と
// 一致し、コードは全て既知の25件内だった。
func bpAttachOffset(raw []byte, bp bpBlock, end int) int {
	for p := bp.start; p+46 <= end && p+46 <= len(raw); p++ {
		if i32(raw, p) == 5 && string(raw[p+4:p+8]) == "None" && raw[p+8] == 0 {
			return p + 17
		}
	}
	return -1
}

func extractDetail(raw []byte) (parts, mats, colors, paint, partPaint []string) {
	// パーツ一覧: メイン6＋武器＋BP（同一IDの重複も出現ごとに表示。
	// BP以降の末尾参照IDは含めない）
	for _, b := range partBlocks(raw) {
		parts = append(parts, partDisplayName(b.id))
	}
	bps := bpBlocks(raw)
	for i, bp := range bps {
		disp := partDisplayName(bp.id)
		end := len(raw)
		if i+1 < len(bps) {
			end = bps[i+1].start
		}
		off := bpAttachOffset(raw, bp, end)
		if off >= 0 && off+29 <= len(raw) {
			disp += tr("（装着位置: ") + attachName(int(raw[off])) + "）"
			// 装着位置バイト直後に7 floats: 位置XYZ, 回転Z/Y/X, スケール
			f := func(i int) float64 {
				return float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[off+1+i*4:])))
			}
			px, py, pz := f(0)*6, f(1)*6, f(2)*6
			rz, ry, rx := f(3)/0.4, f(4)/0.9, f(5)/0.6
			sc := 0.0
			if f(6) > 0 {
				sc = interpInverse(bpScalePoints, f(6))
			}
			disp += fmt.Sprintf(tr(" 位置 X%+.0f Y%+.0f Z%+.0f／回転 X%+.0f Y%+.0f Z%+.0f／スケール%+.0f"), px, py, pz, rx, ry, rz, sc)
		}
		parts = append(parts, disp)
	}
	seen := map[string]bool{}
	for _, m := range matRe.FindAll(raw, -1) {
		id := string(m)
		if !seen[id] {
			seen[id] = true
			mats = append(mats, id)
		}
	}
	// ペイント色候補: [R,G,B,100] + float(0.5 or 1.0) の並び
	seen = map[string]bool{}
	counts := map[string]int{}
	for i := 0; i+8 <= len(raw); i++ {
		if raw[i+3] == 100 &&
			(bytes.Equal(raw[i+4:i+8], []byte{0, 0, 0, 0x3f}) ||
				bytes.Equal(raw[i+4:i+8], []byte{0, 0, 0x80, 0x3f})) {
			hex := fmt.Sprintf("#%02X%02X%02X", raw[i], raw[i+1], raw[i+2])
			counts[hex]++
			if !seen[hex] {
				seen[hex] = true
				colors = append(colors, hex)
			}
		}
	}
	for i, c := range colors {
		colors[i] = fmt.Sprintf("%s (x%d)", c, counts[c])
	}
	// ベースペイント: [R,G,B,100][ラフネス float][1][メタリック float]
	seen = map[string]bool{}
	counts = map[string]int{}
	for i := 0; i+16 <= len(raw); i++ {
		if raw[i+3] != 100 || i32(raw, i+8) != 1 {
			continue
		}
		rough := math.Float32frombits(binary.LittleEndian.Uint32(raw[i+4:]))
		metal := math.Float32frombits(binary.LittleEndian.Uint32(raw[i+12:]))
		if rough < 0 || rough > 1 || metal < 0 || metal > 1 {
			continue
		}
		entry := fmt.Sprintf(tr("#%02X%02X%02X メタリック%d ラフネス%d"),
			raw[i], raw[i+1], raw[i+2], int(metal*100+0.5), int(rough*100+0.5))
		counts[entry]++
		if !seen[entry] {
			seen[entry] = true
			paint = append(paint, entry)
		}
	}
	for i, p := range paint {
		paint[i] = fmt.Sprintf("%s (x%d)", p, counts[p])
	}

	// パーツごとのペイント: パーツブロック先頭のベース色＋パネルライン＋グロー
	// 同一IDのパーツが複数あっても出現ごとに表示する。
	for _, b := range partBlocks(raw) {
		// ペイント探索はブロック先頭4000バイトまで（デカール投影データの誤検出防止）
		end := b.end
		if end > b.start+4000 {
			end = b.start + 4000
		}
		label := b.label
		// ベースペイント（ブロック内の最初の色）
		for i := b.start; i+24 <= end; i++ {
			if raw[i+3] != 100 || i32(raw, i+8) != 1 {
				continue
			}
			rough := math.Float32frombits(binary.LittleEndian.Uint32(raw[i+4:]))
			metal := math.Float32frombits(binary.LittleEndian.Uint32(raw[i+12:]))
			if rough < 0 || rough > 1 || metal < 0 || metal > 1 {
				continue
			}
			// 色分けスロット（最大6つ、232バイト間隔）
			var slots []string
			stride := 232
			for cand := 200; cand < 400; cand++ {
				o := i + cand
				if o+24 <= end && raw[o+3] == 100 && i32(raw, o+8) == 1 {
					stride = cand
					break
				}
			}
			for k := 0; k < 6; k++ {
				o := i + k*stride
				if o+24 > end || raw[o+3] != 100 || i32(raw, o+8) != 1 {
					break
				}
				r2 := math.Float32frombits(binary.LittleEndian.Uint32(raw[o+4:]))
				m2 := math.Float32frombits(binary.LittleEndian.Uint32(raw[o+12:]))
				if r2 < 0 || r2 > 1 || m2 < 0 || m2 > 1 {
					break
				}
				slots = append(slots, fmt.Sprintf("#%02X%02X%02X,%d,%d,#%02X%02X%02X,%d",
					raw[o], raw[o+1], raw[o+2], int(m2*100+0.5), int(r2*100+0.5),
					raw[o+20], raw[o+21], raw[o+22], raw[o+23]))
			}
			panel := fmt.Sprintf("#%02X%02X%02X", raw[i+20], raw[i+21], raw[i+22])
			entry := fmt.Sprintf("%s|#%02X%02X%02X|%d|%d|%s|%d",
				label, raw[i], raw[i+1], raw[i+2],
				int(metal*100+0.5), int(rough*100+0.5), panel, raw[i+23])
			_ = slots
			// グロー: [色,100][発光 float][ラフネス][メタリック]
			for j := i + 24; j+16 <= end; j++ {
				if raw[j+3] != 100 {
					continue
				}
				em := math.Float32frombits(binary.LittleEndian.Uint32(raw[j+4:]))
				gr := math.Float32frombits(binary.LittleEndian.Uint32(raw[j+8:]))
				gm := math.Float32frombits(binary.LittleEndian.Uint32(raw[j+12:]))
				if em >= 0 && em < 1000 && (em > 0 || gm > 0) && gr >= 0 && gr <= 1 && gm >= 0 && gm <= 1 {
					emGame := emissiveGame(float64(em))
					entry += fmt.Sprintf("|#%02X%02X%02X|%d|%d|%.0f",
						raw[j], raw[j+1], raw[j+2],
						int(gm*100+0.5), int(gr*100+0.5), emGame)
					break
				}
			}
			var slotPats []string
			{
				seg := raw[b.start:end]
				var starts []int
				for off := 0; ; {
					j := bytes.Index(seg[off:], []byte("_col"))
					if j < 0 {
						break
					}
					p := off + j
					if p > 20 && bytes.Contains(seg[max(0, p-40):p], []byte("Pattern")) {
						// 同じスロット内の重複（パス2回）を除く
						if len(starts) == 0 || p-starts[len(starts)-1] > 100 {
							starts = append(starts, p)
						}
					}
					off = p + 4
				}
				for k := 0; k < len(slots); k++ {
					if k < len(starts) {
						so := starts[k]
						se := len(seg)
						if k+1 < len(starts) {
							se = starts[k+1]
						}
						slotPats = append(slotPats, patternInfo(seg[so:se]))
					} else {
						slotPats = append(slotPats, "")
					}
				}
			}
			if strings.Count(entry, "|") == 5 {
				entry += "||||"
			}
			// 位置・回転・スケール（内部値）: IAC_ の41バイト前から7 float
			// デカールでブロックが膨らむとIAC_が4000バイトより後になるため
			// ブロック全体（次のパーツまで）から探す。
			tr := ""
			if ia := bytes.Index(raw[b.start:b.end], []byte("IAC_")); ia >= 40 {
				o := b.start + ia - 40
				var vs []string
				for k := 0; k < 7; k++ {
					vs = append(vs, fmt.Sprintf("%.3f", math.Float32frombits(binary.LittleEndian.Uint32(raw[o+4*k:]))))
				}
				tr = strings.Join(vs, ",")
			}
			entry += "|" + strings.Join(slots, ";") + "|" + strings.Join(slotPats, "^") + "|" + tr
			partPaint = append(partPaint, entry)
			break
		}
	}
	return
}

func defaultSavePath() string {
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		return ""
	}
	p := filepath.Join(local, "GB4", "Saved", "SaveGames", "GUNDAMBREAKER4.sav")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return p
}

const appVersion = "v1.0.45"

const indexHTML = `<!DOCTYPE html>
<html lang="__LANG__"><head><meta charset="utf-8">
<title>ガンブレ4 設計図ライブラリ</title>
<style>
body{font-family:"Segoe UI","Yu Gothic UI",sans-serif;background:#10141c;color:#e8ecf4;margin:16px}
h1{font-size:20px;color:#4fc3f7}
input[type=text]{width:560px;padding:6px;background:#1a2130;color:#e8ecf4;border:1px solid #37415c;border-radius:4px}
button{padding:7px 14px;margin:4px;background:#1565c0;color:#fff;border:0;border-radius:4px;cursor:pointer}
button:hover{background:#1e88e5}
.grid{display:flex;flex-wrap:wrap;gap:10px;margin-top:12px}
.card{background:#1a2130;border:2px solid #37415c;border-radius:8px;padding:8px;width:316px}
.card.selectable{-webkit-tap-highlight-color:transparent}
.grid.bulkMode .card.selectable{cursor:pointer}
.grid.bulkMode .card.selectable:hover{border-color:#5b6b8c}
.grid.bulkMode .card button{pointer-events:none;opacity:.35}
.grid.bulkMode .card .chk{pointer-events:none}
.card button:disabled{opacity:.35;cursor:not-allowed}
button:disabled{opacity:.35;cursor:not-allowed}
.bulkToggle.active{background:#ef6c00}
.detailBtn{display:none}
body.detailOn .detailBtn{display:inline-block}
#dlcFlagBox{display:none;border:1px solid #37415c;border-radius:6px;padding:10px;margin:10px 0}
body.detailOn #dlcFlagBox{display:block}
.card .chk{width:20px;height:20px;vertical-align:middle;cursor:pointer}
.card.selected{border-color:#4fc3f7;background:#16324a}
.card img{width:300px;height:70px;display:block;border-radius:4px}
.card .name{font-weight:bold;margin-top:6px}
.card .date{color:#9fb2cc;font-size:13px}
#status{margin:10px 0;color:#ffd54f}
.note{color:#9fb2cc;font-size:13px}
#version{position:absolute;top:16px;right:20px;color:#9fb2cc;font-size:14px}
#libpath{margin:6px 0;color:#9fb2cc;font-size:13px;word-break:break-all}
.modal{display:none;position:fixed;inset:0;background:rgba(0,0,0,.7);overflow:auto}
.modal .box{background:#1a2130;max-width:640px;margin:40px auto;padding:20px;border-radius:10px}
.swatch{display:inline-block;width:18px;height:18px;border:1px solid #888;border-radius:3px;vertical-align:middle;margin-right:8px}
.paintrow{margin:6px 0}
small{color:#9fb2cc}
.tabbar{display:flex;flex-wrap:wrap;gap:2px;margin:10px 0 0;border-bottom:2px solid #37415c}
.tabbtn{background:#1a2130;color:#9fb2cc;border:1px solid #37415c;border-bottom:0;border-radius:6px 6px 0 0;margin:0;padding:7px 12px}
.tabbtn:hover{background:#22304a}
.tabbtn.active{background:#1565c0;color:#fff}
.tabpanel{border:1px solid #37415c;border-top:0;padding:10px;max-height:55vh;overflow:auto}
.secHead{cursor:pointer;user-select:none}
.secHead .fold{color:#4fc3f7;font-size:14px}
body.listView .grid{flex-direction:column;flex-wrap:nowrap}
body.listView .card{width:auto;display:flex;align-items:center;gap:10px;flex-wrap:wrap}
body.listView .card img{width:150px;height:35px}
#searchBox{width:340px}
#toolbar{margin:10px 0}
.backupTable{width:100%;border-collapse:collapse;font-size:13px}
.backupTable td,.backupTable th{border-bottom:1px solid #37415c;padding:6px 4px;text-align:left;vertical-align:top}
select{padding:6px;background:#1a2130;color:#e8ecf4;border:1px solid #37415c;border-radius:4px}
.modal .box.wide{max-width:880px}
</style></head><body>
<div id="version"><span id="versionLabel">バージョン</span> __VERSION__<br><label>言語 / Language: <select id="langSelect" onchange="setLanguage(this.value)"><option value="ja">日本語</option><option value="en">English</option><option value="zh-Hant">繁體中文</option><option value="zh-Hans">简体中文</option></select></label><br><label><input type="checkbox" id="detailToggle" onchange="toggleDetail()"> もっと詳しく表示する</label></div>
<h1>ガンブレ4 設計図ライブラリ</h1>
<div>セーブ: <input type="text" id="savePath">
<button onclick="document.getElementById('saveFile').click()">参照…</button>
<input type="file" id="saveFile" accept=".sav" style="display:none" onchange="pickSave(this)">
<button onclick="doImport()">セーブから取り込む</button>
<button onclick="refresh()">更新</button></div>
<div>CSVフォルダ: <input type="text" id="csvFolder" placeholder="空欄=デフォルト（exeと同じフォルダ／ライブラリフォルダ）">
<button onclick="pickCSVNative()">参照…</button>
<input type="file" id="csvFile" accept=".csv" style="display:none" onchange="pickCSV(this)">
<button onclick="applyCSVFolder()">適用</button></div>
<div id="csvstatus" class="note"></div>
<div id="libpath"></div>
<div id="status"></div>
<div id="gameWarn" style="display:none;background:#5d1a1a;color:#ffd7d7;border:1px solid #c62828;border-radius:6px;padding:10px;margin:10px 0"></div>
<div id="dlcFlagBox">
<div><b>アイテムパックDLC受領フラグの除去</b></div>
<div class="note">他アカウントのセーブが「追加コンテンツの必要なデータのため、使用できません」で開始できない場合、アイテムパック受領フラグを除去すると開始できることがあります。</div>
<div id="dlcFlagStatus" class="note"></div>
<button id="dlcFlagRemoveBtn" onclick="removeDlcFlags()" disabled>対象フラグを除去する</button>
</div>
<div id="toolbar">並び替え: <select id="sortSelect" onchange="changeSort()"><option value="name">名前順</option><option value="added">追加日時順</option><option value="size">サイズ順</option><option value="manual">手動（ドラッグ）</option></select><button id="sortDir" onclick="toggleSortDir()">昇順</button> <span id="sortNote" class="note"></span> 検索: <input type="text" id="searchBox" placeholder="設計図・ジオラマ名／パーツ名で絞り込み" oninput="applySearch()"> <button id="viewToggle" onclick="toggleView()">表示: カード</button><button onclick="showBackups()">バックアップ管理</button><button onclick="openLogFolder()">ログフォルダを開く</button><button onclick="showLog()">最新ログを表示</button><button onclick="checkUpdate()">Check Update</button> <span id="updateStatus" class="note"></span> <span id="searchStatus" class="note"></span></div>
<div class="note">各見出し下の「まとめて選択」を押すと、その見出しのカードだけ選択モードになります。選択モード中はカード全体をクリック／タップで選べます（もう一度押すと解除、選択中は青枠）。カード内のボタン（複製・削除など）は選択モード中は押せません。もう一度「まとめて選択」を押すと通常モードに戻り、ボタンが押せるようになります。「まとめて〜」の一括操作ボタンは、選択モードで1個以上選んだときだけ押せます。書き戻し時は元のセーブが自動バックアップされます。
ゲーム起動中（またはセーブファイル使用中）は、セーブへ書き戻す・セーブ内の設計図／ジオラマを削除するボタンが自動で押せなくなります。ゲームを終了して「更新」を押すと使えるようになります。Steamクラウド競合時はローカル側を選んでください。</div>
<h3 class="secHead" data-sec="current" onclick="toggleSection('current')"><span class="fold">▼</span> 現在の機体</h3>
<div class="secBody" id="sec-current"><div class="grid" id="currentGrid"></div></div>
<h3 class="secHead" data-sec="saveBP" onclick="toggleSection('saveBP')"><span class="fold">▼</span> 現在のセーブデータの設計図 <span id="useSaveBP"></span></h3>
<div class="secBody" id="sec-saveBP">
<div><button class="bulkToggle" id="bulkToggle-saveBP" onclick="toggleBulkMode('saveBP')">まとめて選択</button><button class="bulkOp" data-section="saveBP" disabled onclick="bulkSaveBP('save')">選んだ設計図をまとめてライブラリに保存</button><button class="bulkOp" data-section="saveBP" data-savewrite="1" disabled onclick="bulkSaveBP('del')">選んだ設計図をまとめて削除</button><button id="bulkClear-saveBP" onclick="clearBulkSelection('saveBP')" style="display:none">選択をすべて解除</button> <span id="bulkStatus-saveBP" class="note"></span></div>
<div class="grid" id="saveGrid"></div></div>
<h3 class="secHead" data-sec="libBP" onclick="toggleSection('libBP')"><span class="fold">▼</span> ライブラリの設計図 <span id="useLibBP"></span></h3>
<div class="secBody" id="sec-libBP">
<div><button id="shareImportOpen" onclick="showShareImport()">シェア文字列を取り込む</button><button class="bulkToggle" id="bulkToggle-libBP" onclick="toggleBulkMode('libBP')">まとめて選択</button><button class="bulkOp" data-section="libBP" data-savewrite="1" disabled onclick="bulkLibBP('write')">選んだ設計図をまとめてセーブへ書き戻す</button><button class="bulkOp" data-section="libBP" disabled onclick="bulkLibBP('del')">選んだ設計図をまとめて削除</button><button id="bulkClear-libBP" onclick="clearBulkSelection('libBP')" style="display:none">選択をすべて解除</button> <span id="bulkStatus-libBP" class="note"></span></div>
<div class="grid" id="grid"></div></div>
<h3 class="secHead" data-sec="saveDio" onclick="toggleSection('saveDio')"><span class="fold">▼</span> 現在のセーブデータのジオラマ <span id="useSaveDio"></span></h3>
<div class="secBody" id="sec-saveDio">
<div><button class="bulkToggle" id="bulkToggle-saveDio" onclick="toggleBulkMode('saveDio')">まとめて選択</button><button class="bulkOp" data-section="saveDio" disabled onclick="bulkSaveDio('save')">選んだジオラマをまとめてライブラリに保存</button><button class="bulkOp" data-section="saveDio" data-savewrite="1" disabled onclick="bulkSaveDio('del')">選んだジオラマをまとめて削除</button><button id="bulkClear-saveDio" onclick="clearBulkSelection('saveDio')" style="display:none">選択をすべて解除</button> <span id="bulkStatus-saveDio" class="note"></span></div>
<div class="grid" id="saveDioramas"></div></div>
<h3 class="secHead" data-sec="libDio" onclick="toggleSection('libDio')"><span class="fold">▼</span> ライブラリのジオラマ <span id="useLibDio"></span></h3>
<div class="secBody" id="sec-libDio">
<div><button class="bulkToggle" id="bulkToggle-libDio" onclick="toggleBulkMode('libDio')">まとめて選択</button><button class="bulkOp" data-section="libDio" data-savewrite="1" disabled onclick="bulkLibDio('write')">選んだジオラマをまとめてセーブへ書き戻す</button><button class="bulkOp" data-section="libDio" disabled onclick="bulkLibDio('del')">選んだジオラマをまとめて削除</button><button id="bulkClear-libDio" onclick="clearBulkSelection('libDio')" style="display:none">選択をすべて解除</button> <span id="bulkStatus-libDio" class="note"></span></div>
<div class="grid" id="dioramas"></div></div>
<div class="modal" id="modal" onclick="if(event.target===this)this.style.display='none'">
<div class="box" id="modalBox"></div></div>
<script>
// v1.0.32 多言語対応: 辞書はサーバーから注入（日本語原文→訳文）。
const I18N=__I18N_JSON__;
const LANG='__LANG__';
function t(s){return I18N[s]||s;}
async function setLanguage(lang){
  try{await fetch('/api/language',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({language:lang})});}catch(e){}
  location.reload();
}
function applyStaticI18n(){
  document.title=t(document.title);
  const sel=document.getElementById('langSelect'); if(sel)sel.value=LANG;
  if(LANG==='ja')return;
  const walker=document.createTreeWalker(document.body,NodeFilter.SHOW_TEXT);
  const nodes=[]; while(walker.nextNode())nodes.push(walker.currentNode);
  for(const n of nodes){
    const raw=n.nodeValue, trimmed=raw.trim();
    if(trimmed && I18N[trimmed]) n.nodeValue=raw.replace(trimmed,I18N[trimmed]);
  }
  document.querySelectorAll('[placeholder]').forEach(el=>{el.placeholder=t(el.placeholder);});
  document.querySelectorAll('[title]').forEach(el=>{el.title=t(el.title);});
}
let entries=[], saveList=[], libDios=[];
let sortMode='manual', sortDesc=false, manualOrder=[];
// v1.0.45: ライブラリ並び替え（名前／追加日時／サイズ／手動ドラッグ）。
// 選択状態と手動順序は config.json に保存される。
function sortItems(list){
  const arr=[...list];
  const idx=f=>{const i=manualOrder.indexOf(f);return i<0?Number.MAX_SAFE_INTEGER:i;};
  arr.sort((a,b)=>{
    let c=0;
    if(sortMode==='name')c=(a.name||'').localeCompare(b.name||'','ja');
    else if(sortMode==='added')c=(a.added||0)-(b.added||0);
    else if(sortMode==='size')c=(a.size||0)-(b.size||0);
    else c=idx(a.file)-idx(b.file);
    if(c===0)c=(a.file||'').localeCompare(b.file||'');
    return sortDesc?-c:c;
  });
  return arr;
}
function applySortControls(){
  const sel=document.getElementById('sortSelect'); if(sel)sel.value=sortMode;
  const dir=document.getElementById('sortDir'); if(dir)dir.textContent=sortDesc?t('降順'):t('昇順');
  const note=document.getElementById('sortNote');
  if(note)note.textContent=sortMode==='manual'?t('手動並び替え中はカードをドラッグして順序を変更できます'):'';
}
async function saveSort(){
  try{await post('/api/sort',{mode:sortMode,desc:sortDesc,order:manualOrder});}catch(e){}
}
function changeSort(){sortMode=document.getElementById('sortSelect').value;applySortControls();saveSort();refresh();}
function toggleSortDir(){sortDesc=!sortDesc;applySortControls();saveSort();refresh();}
let dragEl=null;
function makeDraggable(div){
  div.dataset.file=div.dataset.file||'';
  div.draggable=(sortMode==='manual');
  div.ondragstart=ev=>{dragEl=div;ev.dataTransfer.effectAllowed='move';};
  div.ondragover=ev=>{
    if(!dragEl||dragEl===div||dragEl.parentNode!==div.parentNode)return;
    ev.preventDefault();
    const r=div.getBoundingClientRect();
    const after=(ev.clientY-r.top)>r.height/2;
    div.parentNode.insertBefore(dragEl,after?div.nextSibling:div);
  };
  div.ondrop=ev=>ev.preventDefault();
  div.ondragend=()=>{
    dragEl=null;
    const order=[];
    for(const gid of ['grid','dioramas']){
      document.querySelectorAll('#'+gid+' .card').forEach(c=>{if(c.dataset.file)order.push(c.dataset.file);});
    }
    if(order.length)manualOrder=order;
    saveSort();
  };
}
let selSaveBP=new Set(), selLibBP=new Set(), selSaveDio=new Set(), selLibDio=new Set();
// 「まとめて選択」モード（v1.0.20でセクション単位に変更）。
// 各セクションの「まとめて選択」を押した間だけ、そのセクションの
// カード全体クリックで一括選択チェックをトグルでき、カード内の
// ボタンは無効化される。もう一度押すと通常モードに戻る。
// 一括操作ボタンは、選択モード中で1個以上選んでいるときだけ有効。
const bulkSections={
  saveBP:{grid:'saveGrid',set:()=>selSaveBP},
  libBP:{grid:'grid',set:()=>selLibBP},
  saveDio:{grid:'saveDioramas',set:()=>selSaveDio},
  libDio:{grid:'dioramas',set:()=>selLibDio}
};
let bulkModes={saveBP:false,libBP:false,saveDio:false,libDio:false};
// v1.0.22: ゲーム起動中／セーブ使用中はセーブ変更ボタンを無効化する。
// サーバー側でも実行直前に再チェックして拒否するので、UIは表示上の補助。
let saveWriteBlocked=false, saveWriteReason='';
function applySaveGuard(){
  const warn=document.getElementById('gameWarn');
  if(warn){
    warn.style.display=saveWriteBlocked?'':'none';
    warn.textContent=saveWriteBlocked?('⚠ '+saveWriteReason+t('（ライブラリの操作・詳細表示はそのまま使えます）')):'';
  }
  document.querySelectorAll('button.saveWrite').forEach(b=>{
    b.disabled=saveWriteBlocked;
    b.title=saveWriteBlocked?saveWriteReason:'';
  });
  if(typeof updateDlcFlagButton==='function')updateDlcFlagButton();
  applyBulkMode();
}
async function pollGameStatus(){
  try{
    const r=await fetch('/api/game-status'); const d=await r.json();
    const blocked=!!d.saveWriteBlocked, reason=d.reason||'';
    if(blocked!==saveWriteBlocked||reason!==saveWriteReason){
      saveWriteBlocked=blocked; saveWriteReason=reason; applySaveGuard();
    }
  }catch(e){}
}
setInterval(pollGameStatus,5000);
function applyBulkMode(){
  for(const sec in bulkSections){
    const mode=bulkModes[sec], set=bulkSections[sec].set();
    const grid=document.getElementById(bulkSections[sec].grid);
    if(grid){
      grid.classList.toggle('bulkMode',mode);
      grid.querySelectorAll('.card button').forEach(b=>{b.disabled=mode||(saveWriteBlocked&&b.classList.contains('saveWrite'));if(b.classList.contains('saveWrite'))b.title=saveWriteBlocked?saveWriteReason:'';});
      grid.querySelectorAll('.card .chk').forEach(c=>{c.disabled=!mode;});
    }
    const btn=document.getElementById('bulkToggle-'+sec);
    if(btn){
      btn.classList.toggle('active',mode);
      btn.textContent=mode?t('まとめて選択中（押すと終了）'):t('まとめて選択');
    }
    const clear=document.getElementById('bulkClear-'+sec);
    if(clear)clear.style.display=(mode&&set.size)?'':'none';
    const st=document.getElementById('bulkStatus-'+sec);
    if(st)st.textContent=mode
      ?(t('選択モード: カード全体を押して選択／解除できます（選択中 ')+set.size+t('件）'))
      :(set.size?(t('選択中 ')+set.size+t('件（「まとめて選択」で変更できます）')):'');
    document.querySelectorAll('.bulkOp[data-section="'+sec+'"]').forEach(b=>{
      b.disabled=!(mode&&set.size>0)||(saveWriteBlocked&&b.dataset.savewrite==='1');
      if(b.dataset.savewrite==='1')b.title=saveWriteBlocked?saveWriteReason:'';
    });
  }
}
function toggleBulkMode(sec){bulkModes[sec]=!bulkModes[sec];applyBulkMode();}
function clearBulkSelection(sec){
  bulkSections[sec].set().clear();
  const grid=document.getElementById(bulkSections[sec].grid);
  if(grid){
    grid.querySelectorAll('.card .chk').forEach(c=>{c.checked=false;});
    grid.querySelectorAll('.card.selected').forEach(d=>d.classList.remove('selected'));
  }
  applyBulkMode();
}
// 「もっと詳しく表示する」は詳細ボタンの表示切替だけにする（v1.0.19）。
// 以前は押すたびに /api/entries を再取得し、全設計図・セーブ・CSVを
// 再パースしていたため表示まで待たされていた。詳細データ自体は
// 取得済みデータに含まれているので、再取得は不要。
function toggleDetail(){
  const on=document.getElementById('detailToggle').checked;
  document.body.classList.toggle('detailOn',on);
  if(on)refreshDlcFlags();
}
// v1.0.43: アイテムパックDLC受領フラグ除去（詳細表示ON時のみ表示）。
let dlcFlagsPresent=[];
function updateDlcFlagButton(){
  const btn=document.getElementById('dlcFlagRemoveBtn');
  if(btn){btn.disabled=saveWriteBlocked||!dlcFlagsPresent.length;
    btn.title=saveWriteBlocked?saveWriteReason:'';}
}
async function refreshDlcFlags(){
  const st=document.getElementById('dlcFlagStatus');
  try{
    const d=await post('/api/dlc-flags',{savePath:document.getElementById('savePath').value});
    if(d.error){dlcFlagsPresent=[];st.textContent=t('エラー: ')+d.error;updateDlcFlagButton();return;}
    dlcFlagsPresent=d.present||[];
    st.innerHTML=(d.flags||[]).map(f=>esc(f)+': '+(dlcFlagsPresent.includes(f)?t('あり'):t('なし'))).join('<br>')
      +(dlcFlagsPresent.length?'':('<br>'+t('対象フラグはありません。除去の必要はありません。')));
  }catch(e){dlcFlagsPresent=[];st.textContent=t('エラー: ')+e;}
  updateDlcFlagButton();
}
async function removeDlcFlags(){
  if(!dlcFlagsPresent.length)return;
  const msg=t('次のフラグをセーブから除去します:\n')+dlcFlagsPresent.join('\n')
    +t('\n\n実行前に自動バックアップを作成します。自己責任で実行してください。ゲームを終了し、Steamクラウド同期を止めた状態（オフライン推奨）で行ってください。\n続行しますか？');
  if(!confirm(msg))return;
  const d=await post('/api/dlc-flags-remove',{savePath:document.getElementById('savePath').value});
  if(d.error){alert(t('エラー: ')+d.error);return;}
  alert(t('フラグを除去しました。\nバックアップ: ')+d.backup);
  refresh();
}
function makeSelectable(div,sec,set,key){
  div.classList.add('selectable');
  const chk=div.querySelector('.chk');
  // 選択Setは常に現在のものを参照する。refresh時の剪定でSetを
  // 差し替えると、描画済みカードが古いSetを更新してカウントが
  // 0のままになるため（v1.0.30修正）。
  const curSet=()=>bulkSections[sec].set();
  chk.checked=curSet().has(key);
  chk.disabled=!bulkModes[sec];
  div.classList.toggle('selected',chk.checked);
  chk.onchange=()=>{chk.checked?curSet().add(key):curSet().delete(key);div.classList.toggle('selected',chk.checked);applyBulkMode();};
  div.onclick=ev=>{
    if(!bulkModes[sec])return;
    // 選択モード中はカード内ボタン・チェックボックスは pointer-events:none
    // なので、ボタンの上を押してもカード全体のクリックとして扱われる。
    chk.checked=!chk.checked;
    chk.dispatchEvent(new Event('change'));
  };
}
async function pickCSVNative(){
  // exe側でWindows標準のファイル選択ダイアログを開き、元のパスをそのまま参照する
  // （コピーしないので、元のCSVを編集すれば「更新」で反映される）
  try{
    const r=await post('/api/pick-csv',{});
    if(r.cancelled)return;
    if(r.error)throw new Error(r.error);
    document.getElementById('csvFolder').value=r.csvFolder;
    refresh();
  }catch(e){
    // ダイアログが開けない環境ではブラウザのファイル選択にフォールバック
    document.getElementById('csvFile').click();
  }
}
async function pickCSV(input){
  const f=input.files[0]; if(!f)return;
  const buf=await f.arrayBuffer();
  const r=await fetch('/api/upload-csv?name='+encodeURIComponent(f.name),
    {method:'POST',body:buf});
  const d=await r.json();
  if(d.error){alert(t('エラー: ')+d.error);return;}
  document.getElementById('csvFolder').value=d.csvFolder;
  refresh();
}
async function applyCSVFolder(){
  const folder=document.getElementById('csvFolder').value;
  const r=await post('/api/csv-folder',{folder});
  if(r.error){alert(t('エラー: ')+r.error);return;}
  refresh();
}
async function refresh(){
  const r=await fetch('/api/entries'); const d=await r.json();
  entries=d.entries; document.getElementById('savePath').value=d.savePath;
  if(d.sort){sortMode=d.sort.mode||'manual';sortDesc=!!d.sort.desc;manualOrder=d.sort.order||[];}
  libDios=sortItems(d.libDioramas||[]); applySortControls();
  saveWriteBlocked=!!d.saveWriteBlocked; saveWriteReason=d.saveWriteReason||'';
  document.getElementById('useSaveBP').textContent=t('（使用量 ')+(d.saveEntries||[]).length+' / 50）';
  document.getElementById('useLibBP').textContent=t('（ライブラリ内 ')+entries.length+t('件）');
  window.saveDioCount=(d.dioramas||[]).length; document.getElementById('useSaveDio').textContent=t('（使用量 ')+(d.dioramas||[]).length+' / 10）';
  document.getElementById('useLibDio').textContent=t('（ライブラリ内 ')+(d.libDioramas||[]).length+t('件）');
  document.getElementById('libpath').textContent=t('ライブラリ保存場所: ')+d.libraryPath;
  document.getElementById('csvFolder').value=d.csvFolder||'';
  document.getElementById('csvstatus').textContent=(d.csvFiles&&d.csvFiles.length)
    ?(t('CSV読込中: ')+d.csvCount+t('件（')+'ja:'+((d.csvCounts||{}).ja||0)+' en:'+((d.csvCounts||{}).en||0)+' zh-Hant:'+((d.csvCounts||{})['zh-Hant']||0)+' zh-Hans:'+((d.csvCounts||{})['zh-Hans']||0)+' / '+d.csvFiles.join(' / ')+'）'
      +((d.csvSkipped>0)?(' / '+t('未知の言語コードの読み飛ばし: ')+d.csvSkipped+t('件（')+Object.keys(d.csvSkippedByCode||{}).sort().map(k=>k+':'+d.csvSkippedByCode[k]).join(' ')+'）'):''))
    :t('CSV未読込: part_names.csv が見つかりません（IDのまま表示されます）');
  saveList=d.saveEntries||[];
  // 陳腐化した一括選択を描画前に剪定する。Set自体は差し替えず
  // 中身だけ消す（差し替えると描画済みカードと参照がずれる）。
  const prune=(set,valid)=>{for(const v of [...set])if(!valid(v))set.delete(v);};
  prune(selLibBP,f=>entries.some(e=>e.file===f));
  prune(selLibDio,f=>(d.libDioramas||[]).some(x=>(x.file||x)===f));
  prune(selSaveBP,i=>i<saveList.length);
  prune(selSaveDio,i=>(d.dioramas||[]).some(x=>x.index===i));
  const dio=document.getElementById('dioramas'); dio.innerHTML=''; const sdio=document.getElementById('saveDioramas'); sdio.innerHTML=''; renderSave(saveList);
  for(const item of libDios){
    const name=item.file||item; const div=document.createElement('div'); div.className='card';
    div.innerHTML=t('<label><input type="checkbox" class="chk"> 選択</label>')+(item.thumb?'<img src="'+item.thumb+'">':'')+'<div class="name">'+esc(item.name||name)+'</div><div class="date">'+(item.saved||'')+'<br>'+name+t('</div><button class="write saveWrite">セーブへ書き戻す</button><button class="del">削除</button>');
    div.querySelector('.del').onclick=async()=>{if(!confirm(t('ジオラマ「')+(item.name||name)+t('」をライブラリから削除しますか？\n（セーブ内のジオラマは消えません）')))return;const r=await post('/api/diorama-delete',{file:name});if(r.error)alert(t('エラー: ')+r.error);refresh();};
    div.querySelector('.write').onclick=async()=>{if(!confirm(name+t(' をセーブ内の空きスロットに追加します。元のセーブは自動バックアップされます。ゲームは終了していますか？')))return;const r=await post('/api/diorama-import',{file:name});alert(r.error?(t('エラー: ')+r.error):(t('書き戻し完了\nバックアップ: ')+r.backup));refresh();};
    div.dataset.search=(item.name||'')+' '+name; div.dataset.file=name; makeSelectable(div,'libDio',selLibDio,name); makeDraggable(div);
    dio.appendChild(div);
  }
  for(const x of (d.dioramas||[])){
    const div=document.createElement('div'); div.className='card';
    div.innerHTML=t('<label><input type="checkbox" class="chk"> 選択</label>')+(x.thumb?'<img src="'+x.thumb+'">':'')+'<div class="name">'+esc(x.name||(t('ジオラマ ')+(x.index+1)))+'</div><div class="date">'+x.saved+'<br>'+x.bg+t('</div><button class="saveLib">ライブラリに保存</button><button class="delSave saveWrite">削除</button>');
    div.querySelector('.saveLib').onclick=async()=>{const r=await post('/api/diorama-export',{index:x.index});alert(r.error?(t('エラー: ')+r.error):(t('保存しました: ')+r.file));refresh();};
    div.querySelector('.delSave').onclick=async()=>{if(!confirm(t('ジオラマ「')+(x.name||(t('ジオラマ ')+(x.index+1)))+t('」をセーブデータから削除しますか？\n元のセーブは自動バックアップされます。ゲームは終了していますか？')))return;const r=await post('/api/delete-save-diorama',{index:x.index});alert(r.error?(t('エラー: ')+r.error):(t('削除完了\nバックアップ: ')+r.backup));refresh();};
    div.dataset.search=(x.name||'')+' '+(x.bg||''); makeSelectable(div,'saveDio',selSaveDio,x.index);
    sdio.appendChild(div);
  }
  renderCurrent(d.current);
  render();
  applySaveGuard();
  applySearch();
  if(document.getElementById('detailToggle').checked)refreshDlcFlags();
}
function renderCurrent(e){
  const g=document.getElementById('currentGrid'); g.innerHTML='';
  if(!e){g.innerHTML=t('<div class="note">現在の機体データが読み取れませんでした。</div>');return;}
  const div=document.createElement('div'); div.className='card';
  const detail=document.getElementById('detailToggle').checked;
  div.innerHTML=(e.thumb?'<img src="'+e.thumb+'">':'')+'<div class="name"></div><div class="date">'+esc(e.saved||'')+'</div>'+t('<button class="detail detailBtn">詳細</button>')+t('<button class="saveLib">ライブラリに保存</button><button class="share">シェア文字列</button>');
  div.querySelector('.name').textContent=e.name;
  const db=div.querySelector('.detail'); if(db)db.onclick=ev=>{ev.stopPropagation();showDetail(e);};
  div.querySelector('.share').onclick=async()=>{const r=await post('/api/share-export',{current:true});showShare(r);};
  const sb=div.querySelector('.saveLib'); sb.disabled=true; sb.title=t('「現在の機体をライブラリに保存」は一時停止中です。現在の機体から合成した設計図がゲーム保存の設計図と等価か証明できていないためです。ゲーム内で設計図として保存してから「セーブから取り込む」を使ってください。');
  const shb=div.querySelector('.share'); shb.disabled=true; shb.title=t('現在の機体のシェアは一時停止中です。現在の機体から合成した設計図がゲーム保存の設計図と等価か証明できていないためです。ゲーム内で設計図として保存してからシェアしてください。');
  const sn=document.createElement('div');sn.className='note';sn.textContent=t('「現在の機体をライブラリに保存」は一時停止中です。現在の機体から合成した設計図がゲーム保存の設計図と等価か証明できていないためです。ゲーム内で設計図として保存してから「セーブから取り込む」を使ってください。');div.appendChild(sn);
  div.querySelector('.saveLib').onclick=async()=>{
    const name=prompt(t('ライブラリに保存する設計図名'),e.name);
    if(name===null)return;
    const r=await post('/api/current-save',{name});
    alert(r.error?(t('エラー: ')+r.error):(t('ライブラリに保存しました: ')+r.name+(r.warning?('\n'+r.warning):'')));
    refresh();
  };
  if(e.warning){const w=document.createElement('div');w.className='note';w.textContent=e.warning;div.appendChild(w);}
  div.dataset.search=e.name+' '+((e.parts||[]).join(' '));
  g.appendChild(div);
}
function renderSave(list){
  const g=document.getElementById('saveGrid'); g.innerHTML='';
  list.forEach((e,idx)=>{
    const div=document.createElement('div'); div.className='card';
    const detail=document.getElementById('detailToggle').checked;
    div.innerHTML=t('<label><input type="checkbox" class="chk"> 選択</label>')+(e.thumb?'<img src="'+e.thumb+'">':'')+'<div class="name"></div><div class="date">'+e.saved+'</div>'+t('<button class="detail detailBtn">詳細</button>')+t('<button class="saveLib">ライブラリに保存</button><button class="share">シェア文字列</button><button class="delSave saveWrite">削除</button>');
    const db=div.querySelector('.detail'); if(db)db.onclick=ev=>{ev.stopPropagation();showDetail(e);};
    div.querySelector('.share').onclick=async()=>{const r=await post('/api/share-export',{index:idx});showShare(r);};
    div.querySelector('.saveLib').onclick=async()=>{const r=await post('/api/import-one',{index:idx});alert(r.error?(t('エラー: ')+r.error):(t('ライブラリに保存しました: ')+r.name));refresh();};
    div.querySelector('.delSave').onclick=async()=>{if(!confirm(t('設計図「')+e.name+t('」をセーブデータから削除しますか？\n元のセーブは自動バックアップされます。ゲームは終了していますか？')))return;const r=await post('/api/delete-save-blueprint',{index:idx});alert(r.error?(t('エラー: ')+r.error):(t('削除完了\nバックアップ: ')+r.backup));refresh();};
    div.dataset.search=e.name+' '+((e.parts||[]).join(' ')); makeSelectable(div,'saveBP',selSaveBP,idx);
    div.querySelector('.name').textContent=e.name;
    g.appendChild(div);
  });
}
function render(){
  const g=document.getElementById('grid'); g.innerHTML='';
  for(const e of sortItems(entries)){
    const div=document.createElement('div');
    div.className='card';
        const detail=document.getElementById('detailToggle').checked;
    div.innerHTML=t('<label><input type="checkbox" class="chk"> 選択</label>')+(e.thumb?'<img src="'+e.thumb+'">':'')+
      '<div class="name"></div><div class="date">'+e.saved+'</div>'+
      t('<button class="detail detailBtn">詳細・編集</button>')+t('<button class="dup">複製</button><button class="share">シェア文字列</button><button class="write saveWrite">セーブへ書き戻す</button><button class="del">削除</button>');
    div.querySelector('.del').onclick=async ev=>{ev.stopPropagation();
      if(!confirm(t('設計図「')+e.name+t('」をライブラリから削除しますか？\n（セーブ内の設計図は消えません）')))return;
      const d=await post('/api/delete',{file:e.file});
      if(d.error)alert(t('エラー: ')+d.error); refresh();};
    const db=div.querySelector('.detail'); if(db)db.onclick=ev=>{ev.stopPropagation();showDetail(e,true);};
    div.querySelector('.dup').onclick=async ev=>{ev.stopPropagation();
      const d=await post('/api/duplicate',{file:e.file});
      alert(d.error?(t('エラー: ')+d.error):(t('複製しました: ')+d.name)); refresh();};
    div.querySelector('.share').onclick=async ev=>{ev.stopPropagation();const r=await post('/api/share-export',{file:e.file});showShare(r);};
    div.querySelector('.write').onclick=async ev=>{ev.stopPropagation();
      if(!confirm(t('設計図「')+e.name+t('」をセーブ内の空きスロットに追加します。\n元のセーブは自動バックアップされます。\nゲームは終了していますか？')))return;
      await writeBlueprints([e.file]); refresh();};
    if(e.warning){const w=document.createElement('div');w.className='note';w.textContent=e.warning;div.appendChild(w);const wb=div.querySelector('.write');if(wb){wb.disabled=true;wb.title=e.warning;}}
    div.dataset.search=e.name+' '+((e.parts||[]).join(' ')); div.dataset.file=e.file; makeSelectable(div,'libBP',selLibBP,e.file); makeDraggable(div);
    div.querySelector('.name').textContent=e.name;
    g.appendChild(div);
  }
  document.getElementById('status').textContent=
    t('ライブラリ ')+entries.length+t('件（セーブ内上限50件）');
}
async function post(path,body){
  const r=await fetch(path,{method:'POST',headers:{'Content-Type':'application/json'},
    body:JSON.stringify(body)});
  return r.json();
}
async function writeBlueprints(files){
  const savePath=document.getElementById('savePath').value;
  let d=await post('/api/export',{savePath,files});
  if(d.needsConfirm){
    const yes=confirm(t('注意: パーツGUIDが一致しないパーツが')+d.mismatch+t('件あります。\n他セーブ由来の設計図では、パーツを所持していてもゲーム内でスロット表示されないことがあります。\n同一パーツIDの所持個体へ自動で張り替えますか？\n（いいえ: そのまま書き戻します）'));
    d=await post('/api/export',{savePath,files,guidRemap:yes});
  }
  if(d.error){alert(t('エラー: ')+d.error);return;}
  alert(t('書き戻し完了\nバックアップ: ')+d.backup+(d.summary?('\n'+d.summary):''));
}
async function bulkSaveBP(mode){
  const idx=[...selSaveBP].sort((a,b)=>b-a);
  if(!idx.length){alert(t('チェックしてください'));return;}
  if(mode==='del'&&!confirm(t('チェックした')+idx.length+t('件の設計図をセーブデータからまとめて削除しますか？\n元のセーブは自動バックアップされます。')))return;
  for(const i of idx){const r=await post(mode==='del'?'/api/delete-save-blueprint':'/api/import-one',{index:i});if(r.error){alert(t('エラー: ')+r.error);break;}}
  selSaveBP.clear(); refresh();
}
async function bulkLibBP(mode){
  const files=[...selLibBP];
  if(!files.length){alert(t('チェックしてください'));return;}
  if(mode==='write'){
    if(!confirm(t('チェックした')+files.length+t('件の設計図をセーブ内の空きスロットにまとめて追加しますか？\n元のセーブは自動バックアップされます。')))return;
    await writeBlueprints(files);
  }else{
    if(!confirm(t('チェックした')+files.length+t('件の設計図をライブラリからまとめて削除しますか？')))return;
    const r=await post('/api/delete-bulk',{files});if(r.error)alert(t('エラー: ')+r.error);
  }
  selLibBP.clear(); refresh();
}
async function bulkSaveDio(mode){
  const idx=[...selSaveDio].sort((a,b)=>b-a);
  if(!idx.length){alert(t('チェックしてください'));return;}
  if(mode==='del'&&!confirm(t('チェックした')+idx.length+t('件のジオラマをセーブデータからまとめて削除しますか？\n元のセーブは自動バックアップされます。')))return;
  for(const i of idx){const r=await post(mode==='del'?'/api/delete-save-diorama':'/api/diorama-export',{index:i});if(r.error){alert(t('エラー: ')+r.error);break;}}
  selSaveDio.clear(); refresh();
}
async function bulkLibDio(mode){
  const files=[...selLibDio];
  if(!files.length){alert(t('チェックしてください'));return;}
  if(mode==='write'&&(window.saveDioCount||0)+files.length>10){alert(t('ジオラマスロットが足りません（セーブ内')+window.saveDioCount+t('件＋書き戻し')+files.length+t('件、上限10件）。先にあと')+((window.saveDioCount||0)+files.length-10)+t('件分削除してください'));return;}
  if(mode==='write'&&!confirm(t('チェックした')+files.length+t('件のジオラマをセーブ内の空きスロットにまとめて追加しますか？\n元のセーブは自動バックアップされます。')))return;
  if(mode==='del'&&!confirm(t('チェックした')+files.length+t('件のジオラマをライブラリからまとめて削除しますか？')))return;
  if(mode==='write'){for(const f of files){const r=await post('/api/diorama-import',{file:f});if(r.error){alert(t('エラー: ')+r.error);break;}}}
  else{const r=await post('/api/delete-bulk',{files});if(r.error)alert(t('エラー: ')+r.error);}
  selLibDio.clear(); refresh();
}
async function doImport(){
  const d=await post('/api/import',{savePath:document.getElementById('savePath').value});
  alert(d.error?(t('エラー: ')+d.error):(t('取り込み完了: 新規 ')+(d.added||[]).length+t('件、重複スキップ ')+(d.skipped||[]).length+t('件')));
  refresh();
}
async function pickSave(input){
  const f=input.files[0]; if(!f)return;
  const buf=await f.arrayBuffer();
  const r=await fetch('/api/upload-save?name='+encodeURIComponent(f.name),
    {method:'POST',body:buf});
  const d=await r.json();
  if(d.error){alert(t('エラー: ')+d.error);return;}
  document.getElementById('savePath').value=d.savePath;
  alert(t('セーブを選択しました: ')+f.name+t('\n「セーブから取り込む」で設計図を取り込めます。'));
}
function sgn(n){return (n>0?'+':'')+n;}
function mainScaleGame(internal){const pts=[[-100,0.85],[-50,0.925],[0,1.0],[50,1.078],[100,1.156]];
  if(internal<=pts[0][1])return pts[0][0];
  for(let i=1;i<pts.length;i++){if(internal<=pts[i][1]){const a=pts[i-1],b=pts[i];return a[0]+(internal-a[1])*(b[0]-a[0])/(b[1]-a[1]);}}
  return pts[pts.length-1][0];}
function esc(t){const d=document.createElement('div');d.textContent=t;return d.innerHTML;}
function partTabOf(label){
  if(label.startsWith(t('頭')))return t('頭');
  if(label.startsWith(t('胴体')))return t('胴体');
  if(label.startsWith(t('右腕')))return t('右腕');
  if(label.startsWith(t('左腕')))return t('左腕');
  if(label.startsWith(t('脚')))return t('脚');
  if(label.startsWith(t('バックパック')))return t('バックパック');
  if(label.startsWith(t('射撃武器')))return t('射撃武器');
  if(label.startsWith(t('近接武器')))return t('近接武器');
  if(label.startsWith(t('盾')))return t('盾');
  if(label.includes('BpHG_'))return bpTabOf(label);
  return t('その他');
}
let bpTabMap={};
function bpTabOf(label){
  const m=label.match(/BpHG_[A-Za-z0-9_]+/);
  if(m && bpTabMap[m[0]])return bpTabMap[m[0]];
  return t('ビルダーズパーツ');
}
function showDetail(e,isLib){
  const detail=document.getElementById('detailToggle').checked;
  const backpackOff=(e.flags||'').includes('VISIBILITY: OFF');
  // ビルダーズパーツごとのタブ名は BP1〜BP8 のみ（v1.0.35。
  // パーツ名はタブ内表示のみ。同一IDのBPが複数あっても出現ごとに
  // タブを作る。サーバー側のbpPaint/editFields/decalのタブ名も同じ）
  bpTabMap={};
  const bpTabs=[];
  (e.parts||[]).filter(p=>p.includes('BpHG_')).forEach(p=>{
    bpTabs.push('BP'+(bpTabs.length+1));
  });
  const tabOrder=[t('頭'),t('胴体'),t('右腕'),t('左腕'),t('脚'),t('バックパック'),t('射撃武器'),t('近接武器'),t('盾'),...bpTabs,t('ビルダーズパーツ'),t('その他')];
  const tabs={}; tabOrder.forEach(t=>tabs[t]='');
  const addTo=(tab,html)=>{if(!(tab in tabs))tabs[tab]='';tabs[tab]+=html;};
  // パーツごとのペイント表示
  for(const p of (detail?(e.partPaint||[]):[])){
    const f=p.split('|');
    if(backpackOff && f[0].startsWith(t('バックパック')))continue;
    let h='<div class="paintrow"><b>'+esc(f[0])+'</b>';
    if(f.length>6 && f[6]) h+='<br><span class="swatch" style="background:'+f[6]+t('"></span>グロー色 ')+f[6]+
      t(' ／ 金属感 ')+f[7]+t(' ／ 表面の粗さ ')+f[8]+t(' ／ エミッシブパワー')+f[9];
    const slots=(f[10]||'').split(';').filter(x=>x);
    slots.forEach((sl,idx)=>{const v=sl.split(',');
      h+=t('<br>色分け')+(idx+1)+': <span class="swatch" style="background:'+v[0]+'"></span>'+v[0]+
      t(' ／ 金属感 ')+v[1]+t(' ／ 表面の粗さ ')+v[2]+
      t(' ／ パネルライン <span class="swatch" style="background:')+v[3]+'"></span>'+v[3]+t(' 濃度 ')+v[4];});
    (f[11]||'').split('^').forEach((patStr,si)=>{
      const pat=patStr.split('~');
      if(!pat[0])return;
      const patParts=pat[0].split(';');
      h+=t('<br>色分け')+(si+1)+t('のパターン: ')+esc(patParts[0])+t(' ／ アングル ')+patParts[1]+t(' ／ ノーマル強度 ')+patParts[2]+
      t(' ／ 位置X ')+patParts[3]+t(' ／ 位置Y ')+patParts[4]+t(' ／ タイリングX')+patParts[5]+t(' ／ タイリングY')+patParts[6];
      (pat[1]||'').split(';').filter(x=>x).forEach((pc,idx)=>{const v=pc.split(',');
        h+=t('<br>　パターン色')+(idx+1)+': <span class="swatch" style="background:'+v[0]+'"></span>'+v[0]+
        t(' ／ 濃度 ')+v[1]+t(' ／ エミッシブパワー')+v[2]+t(' ／ 質感上書き ')+(v[3]=='1'?'ON':'OFF')+
        t(' ／ 表面の粗さ ')+v[4];});});
    if(f[12]){const v=f[12].split(',').map(Number);
      const div=f[0].includes('BACKPACK')?15:30;
      const px=Math.round(v[0]*div),py=Math.round(v[1]*div),pz=Math.round(v[2]*div);
      const sc=v[6]>0?Math.round(mainScaleGame(v[6])):0;
      h+=t('<br>位置 X ')+(px>0?'+':'')+px+' ／ Y '+(py>0?'+':'')+py+' ／ Z '+(pz>0?'+':'')+pz+
      t('<br>回転 X ')+sgn(Math.round(v[5]/(f[0].includes('BACKPACK')?0.6:0.15)))+
      ' ／ Y '+sgn(Math.round(v[4]/(f[0].includes('BACKPACK')?0.9:0.25)))+
      ' ／ Z '+sgn(Math.round(v[3]/(f[0].includes('BACKPACK')?0.4:0.09)))+
      t('<br>スケール ')+(sc>0?'+':'')+sc;}else{h+=t('<br>位置・回転・スケール: デフォルト（記録なし）');}
    h+='</div>';
    addTo(partTabOf(f[0]),h);
  }
  // ウェザリング（パーツ名の接頭辞で振り分け）
  for(const w of (e.weather||[])){if(backpackOff && w.startsWith(t('バックパック')))continue;addTo(partTabOf(w),t('<h4>ウェザリング</h4><p>')+esc(w)+'</p>');}
  // ビルダーズパーツの装着情報（出現順にBPタブへ）
  const bpInfo=(e.parts||[]).filter(p=>p.includes('BpHG_'));
  bpInfo.forEach((p,i)=>addTo(bpTabs[i]||t('ビルダーズパーツ'),'<p>'+esc(p.replace(/（BpHG_[A-Za-z0-9_]+）/,''))+'</p>'));
  // ビルダーズパーツのペイント（色枠ごと。f[0]=タブ名、f[1]=色分けN）
  for(const p of (e.bpPaint||[])){
    const f=p.split('|');
    let h='<div class="paintrow"><b>'+esc(f[1])+t(' ペイント</b><br><span class="swatch" style="background:')+f[2]+'"></span>'+f[2]+
    t(' ／ 金属感 ')+f[3]+t(' ／ 表面の粗さ ')+f[4]+t(' ／ パネルライン <span class="swatch" style="background:')+f[5]+'"></span>'+f[5]+t(' 濃度 ')+f[6];
    const pat=(f[7]||'').split('~');
    if(pat[0]){const patParts=pat[0].split(';');
      h+=t('<br>パターン: ')+esc(patParts[0])+t(' ／ アングル ')+patParts[1]+t(' ／ ノーマル強度 ')+patParts[2]+t(' ／ 位置X ')+patParts[3]+t(' ／ 位置Y ')+patParts[4]+t(' ／ タイリングX ')+patParts[5]+t(' ／ タイリングY ')+patParts[6];
      (pat[1]||'').split(';').filter(x=>x).forEach((pc,idx)=>{const v=pc.split(',');
        h+=t('<br>　パターン色')+(idx+1)+': <span class="swatch" style="background:'+v[0]+'"></span>'+v[0]+t(' ／ 濃度 ')+v[1]+t(' ／ エミッシブパワー ')+v[2]+t(' ／ 質感上書き ')+(v[3]=='1'?'ON':'OFF')+t(' ／ 表面の粗さ ')+v[4];});}
    h+='</div>';
    addTo(f[0],h);
  }
  // その他（フラグ）とデカール（所属パーツのタブへ。注記はその他へ）
  if(e.flags)addTo(t('その他'),'<p>'+esc(e.flags)+'</p>');
  for(const d of (e.decal||[])){
    if(d.startsWith('※')){addTo(t('その他'),'<p>'+esc(d)+'</p>');continue;}
    if(backpackOff && d.startsWith(t('バックパック')))continue;
    const bpTab=bpTabs.find(t=>d.startsWith(t+' '));
    addTo(bpTab||partTabOf(d),t('<h4>デカール</h4><p>')+esc(d)+'</p>');
  }
  // 編集フィールド（パーツごとに振り分け。入力欄は全タブ分をDOMに保持するので切り替えても消えない）
  if(isLib && e.editFields){
    for(const f of e.editFields){
      if(backpackOff && f.label.startsWith(t('バックパック')) && f.label!==t('バックパックVISIBILITY'))continue;
      let h;
      if(f.type==='color')h='<div class="paintrow">'+esc(f.label)+' <input type="color" id="ef_'+f.id+'" value="'+f.value+'"> '+f.value+'</div>';
      else if(f.type==='select'){h='<div class="paintrow">'+esc(f.label)+' <select id="ef_'+f.id+'">'+f.options.map(o=>'<option value="'+o.value+'"'+(o.value===f.value?' selected':'')+'>'+esc(o.label)+'</option>').join('')+'</select></div>';}
      else h='<div class="paintrow">'+esc(f.label)+' <input type="number" id="ef_'+f.id+'" value="'+f.value+'" min="'+f.min+'" max="'+f.max+'" style="width:80px"></div>';
      addTo((backpackOff && f.label===t('バックパックVISIBILITY'))?t('その他'):(f.tab||partTabOf(f.label)),h);
    }
  }
  let h='<h2>'+esc(e.name)+'</h2>';
  h+=t('<p>更新日時: ')+esc(e.saved)+t('<br>データサイズ: ')+e.size.toLocaleString()+t(' バイト</p>');
  h+=t('<p><small>金属感（メタリック）と表面の粗さ（ラフネス）は0〜100です。パーツごとのタブで切り替えてください。</small></p>');
  if(isLib && e.editFields){
    h+=t('<h3>パラメーター編集（ライブラリ内のみ）</h3>');
    h+=t('<p><small>編集はライブラリの設計図ファイルに保存されます（元のセーブデータは変更されません）。保存前にバックアップが作られます。サムネイルは更新されません。元の設計図を残したい場合は、先に「複製」してからコピーを編集してください。タブを切り替えても入力中の内容は保持されます。</small></p>');
    h+=t('<div class="paintrow">設計図名 <input type="text" id="editName" style="width:300px" value="')+esc(e.name)+'"></div>';
  }
  const visible=tabOrder.filter(t=>tabs[t]).concat(Object.keys(tabs).filter(t=>!tabOrder.includes(t)&&tabs[t]));
  h+='<div class="tabbar">'+visible.map((t,i)=>'<button class="tabbtn'+(i===0?' active':'')+'" data-tab="'+i+'">'+esc(t)+'</button>').join('')+'</div>';
  visible.forEach((t,i)=>{
    h+='<div class="tabpanel" id="tab_'+i+'"'+(i===0?'':' style="display:none"')+'>'+tabs[t]+'</div>';
  });
  if(isLib && e.editFields){
    h+=t('<p><button id="editSave">編集を保存</button> <button id="editDup">複製してから編集</button></p>');
  }
  document.getElementById('modalBox').className='box';
  document.getElementById('modalBox').innerHTML=h;
  document.getElementById('modal').style.display='block';
  document.querySelectorAll('.tabbtn').forEach(btn=>{
    btn.onclick=()=>{
      document.querySelectorAll('.tabbtn').forEach(b=>b.classList.toggle('active',b===btn));
      visible.forEach((t,i)=>{
        document.getElementById('tab_'+i).style.display=(String(i)===btn.dataset.tab)?'block':'none';
      });
    };
  });
  if(isLib && e.editFields){
    document.getElementById('editSave').onclick=async()=>{
      const edits={};
      for(const f of e.editFields){const el=document.getElementById('ef_'+f.id);if(el)edits[f.id]=el.value;}
      const d=await post('/api/edit',{file:e.file,name:document.getElementById('editName').value,edits});
      alert(d.error?(t('エラー: ')+d.error):t('編集を保存しました'));
      if(!d.error){document.getElementById('modal').style.display='none';refresh();}
    };
    document.getElementById('editDup').onclick=async()=>{
      const d=await post('/api/duplicate',{file:e.file});
      if(d.error){alert(t('エラー: ')+d.error);return;}
      alert(t('複製しました: ')+d.name+t('\n一覧でコピーの「詳細・編集」を開いて編集してください。'));
      document.getElementById('modal').style.display='none';refresh();
    };
  }
}
function showShare(r){
  if(r.error){alert(t('エラー: ')+r.error);return;}
  const box=document.getElementById('modalBox');
  box.className='box';
  box.innerHTML=t('<h2>シェア文字列: ')+esc(r.name||'')+'</h2>'+
  t('<p><small>文字列の長さ: ')+r.code.length.toLocaleString()+t('文字。')+(r.code.length>10000?t('デカール等のデータが多いため長くなっています。'):'')+t('この文字列を他のユーザーに渡すと、相手のツールでライブラリに取り込めます。サムネイルは含まれません。未所有パーツを含む設計図やサムネイルが空の設計図をゲーム内で開いた場合の挙動は未確認です。ジオラマは対象外です。</small></p>')+
  '<textarea id="shareOut" rows="8" style="width:100%;background:#10141c;color:#e8ecf4"></textarea>'+
  t('<p><button id="shareCopy">コピー</button> <button id="shareClose">閉じる</button></p>');
  const ta=document.getElementById('shareOut'); ta.value=r.code; ta.select();
  document.getElementById('modal').style.display='block';
  document.getElementById('shareCopy').onclick=async()=>{
    ta.select();
    try{await navigator.clipboard.writeText(ta.value);alert(t('コピーしました'));}
    catch(e){document.execCommand('copy');alert(t('コピーしました'));}
  };
  document.getElementById('shareClose').onclick=()=>{document.getElementById('modal').style.display='none';};
}
function showShareImport(){
  const box=document.getElementById('modalBox');
  box.className='box';
  box.innerHTML=t('<h2>シェア文字列の取り込み</h2>')+
  t('<p><small>他のユーザーからもらったシェア文字列（GB4BP1: で始まる文字列）を貼り付けると、ライブラリに設計図として取り込まれます。サムネイルは含まれないため空の画像になります（ゲーム内で再保存すると更新されます）。未所有パーツを含む設計図やサムネイルが空の設計図をゲーム内で開いた場合の挙動は未確認です。ジオラマのシェアは対象外です。</small></p>')+
  '<textarea id="shareCode" rows="6" style="width:100%;background:#10141c;color:#e8ecf4;border:1px solid #37415c;border-radius:4px" placeholder="GB4BP1:..."></textarea>'+
  t('<p>設計図名（空欄なら文字列内の名前）: <input type="text" id="shareName" style="width:300px"></p>')+
  t('<p><button id="shareImportDo">ライブラリに取り込む</button> <button id="shareImportClose">閉じる</button></p>');
  document.getElementById('modal').style.display='block';
  document.getElementById('shareCode').focus();
  document.getElementById('shareImportDo').onclick=doShareImport;
  document.getElementById('shareImportClose').onclick=()=>{document.getElementById('modal').style.display='none';};
}
async function doShareImport(){
  const code=document.getElementById('shareCode').value;
  const name=document.getElementById('shareName').value;
  if(!code.trim()){alert(t('シェア文字列を貼り付けてください'));return;}
  const r=await post('/api/share-import',{code,name});
  alert(r.error?(t('エラー: ')+r.error):(t('ライブラリに取り込みました: ')+r.name));
  if(!r.error){document.getElementById('modal').style.display='none';refresh();}
}
// v1.0.24: 検索・表示切替・セクション折りたたみ（状態はブラウザに保持）
let viewMode=localStorage.getItem('gb4View')||'card';
function applyView(){
  document.body.classList.toggle('listView',viewMode==='list');
  const b=document.getElementById('viewToggle');
  if(b)b.textContent=t('表示: ')+(viewMode==='list'?t('リスト'):t('カード'));
}
function toggleView(){
  viewMode=(viewMode==='list')?'card':'list';
  localStorage.setItem('gb4View',viewMode);
  applyView();
}
let collapsed={};
try{collapsed=JSON.parse(localStorage.getItem('gb4Collapsed')||'{}');}catch(e){collapsed={};}
function applySections(){
  document.querySelectorAll('.secHead').forEach(h=>{
    const sec=h.dataset.sec;
    const body=document.getElementById('sec-'+sec);
    const c=!!collapsed[sec];
    if(body)body.style.display=c?'none':'';
    const f=h.querySelector('.fold');
    if(f)f.textContent=c?'▶':'▼';
  });
}
function toggleSection(sec){
  collapsed[sec]=!collapsed[sec];
  localStorage.setItem('gb4Collapsed',JSON.stringify(collapsed));
  applySections();
}
function applySearch(){
  const box=document.getElementById('searchBox');
  const q=((box&&box.value)||'').trim().toLowerCase();
  let shown=0,total=0;
  document.querySelectorAll('.grid .card').forEach(card=>{
    total++;
    const t=(card.dataset.search||card.textContent||'').toLowerCase();
    const hit=!q||t.includes(q);
    card.style.display=hit?'':'none';
    if(hit)shown++;
  });
  const st=document.getElementById('searchStatus');
  if(st)st.textContent=q?(t('検索結果 ')+shown+' / '+total+t('件')):'';
}
// v1.0.24: バックアップ管理画面
function fmtSize(n){
  if(n>=1024*1024)return (n/1024/1024).toFixed(1)+' MB';
  if(n>=1024)return Math.round(n/1024)+' KB';
  return n+' B';
}

async function openLogFolder(){
  const r=await post('/api/open-log-folder',{});
  if(r.error)alert(t('エラー: ')+r.error+t('\nログフォルダ: ')+(r.logDir||''));
}
async function showLog(){
  const r=await fetch('/api/log-info'); const d=await r.json();
  let h=t('<h3>デバッグログ</h3>');
  h+=t('<p><small>ログフォルダ: ')+esc(d.logDir||'')+t('<br>最新ログ: ')+esc(d.latestLog||t('（まだありません）'))+t('<br>不具合の報告時は「最新ログをダウンロード」で保存したファイルをそのまま送ってください。</small></p>');
  h+=t('<div><button onclick="openLogFolder()">ログフォルダを開く</button>')
    +t('<button onclick="location.href=\'/api/log-download\'">最新ログをダウンロード</button>')
    +t('<button onclick="copyLog()">表示中のログをコピー</button>')
    +t('<button onclick="document.getElementById(\'modal\').style.display=\'none\'">閉じる</button></div>');
  h+='<pre id="logTail" style="white-space:pre-wrap;word-break:break-all;background:#10141c;border:1px solid #37415c;border-radius:6px;padding:10px;max-height:55vh;overflow:auto;font-size:12px"></pre>';
  const box=document.getElementById('modalBox'); box.className='box wide'; box.innerHTML=h;
  document.getElementById('logTail').textContent=d.tail||t('（ログがまだありません）');
  document.getElementById('modal').style.display='block';
  const pre=document.getElementById('logTail'); pre.scrollTop=pre.scrollHeight;
}
async function copyLog(){
  const logText=document.getElementById('logTail').textContent;
  try{await navigator.clipboard.writeText(logText);alert(t('コピーしました'));}
  catch(e){alert(t('コピーできませんでした。「最新ログをダウンロード」を使ってください。'));}
}
async function showBackups(){
  const r=await fetch('/api/backups'); const d=await r.json();
  window._backups=d.backups||[];
  const days=d.retentionDays||0;
  let h=t('<h3>バックアップ管理</h3>');
  h+=t('<p><small>保存場所: ')+esc(d.backupFolder||'')+t('（日付別フォルダ）<br>')
    +t('書き戻し・削除・復元の前に、元のセーブが自動でここへ保存されます。')
    +t('旧バージョンがセーブの隣に作ったバックアップも表示されます（自動削除の対象外です）。</small></p>');
  h+=t('<p>バックアップを保存する期間: <select id="retentionSel" onchange="applyRetention()">')
    +[[1,t('1日')],[7,t('7日')],[14,t('14日')],[28,t('28日')],[0,t('削除しない')]]
      .map(o=>'<option value="'+o[0]+'"'+(days===o[0]?' selected':'')+'>'+o[1]+'</option>').join('')
    +t('</select> <small>期間を過ぎたバックアップは自動で削除されます（セーブ本体やライブラリの設計図は削除されません）。</small></p>');
  if(!window._backups.length){
    h+=t('<p class="note">バックアップはまだありません。</p>');
  }else{
    h+=t('<table class="backupTable"><tr><th>日時</th><th>操作</th><th>サイズ</th><th>ファイル</th><th></th></tr>');
    window._backups.forEach((b,i)=>{
      h+='<tr><td>'+esc(b.date)+'</td><td>'+esc(b.op||'')+'</td><td>'+fmtSize(b.size)+'</td>'
        +'<td><small>'+esc(b.name)+'</small></td>'
        +'<td><button class="saveWrite" onclick="restoreBackupIdx('+i+t(')">復元</button>')
        +'<button onclick="deleteBackupIdx('+i+t(')">削除</button></td></tr>');
    });
    h+='</table>';
  }
  h+=t('<p><button onclick="document.getElementById(\'modal\').style.display=\'none\'">閉じる</button></p>');
  const box=document.getElementById('modalBox');
  box.className='box wide';
  box.innerHTML=h;
  document.getElementById('modal').style.display='block';
  applySaveGuard();
}
async function applyRetention(){
  const days=Number(document.getElementById('retentionSel').value);
  const r=await post('/api/backup-retention',{days});
  if(r.error){alert(t('エラー: ')+r.error);return;}
  if(r.removed)alert(t('保持期間を過ぎたバックアップを')+r.removed+t('件削除しました。'));
  showBackups();
}
async function restoreBackupIdx(i){
  const b=window._backups[i]; if(!b)return;
  if(!confirm(t('バックアップ「')+b.name+'」（'+b.date+t('）をセーブデータに復元しますか？\n現在のセーブは復元前に自動バックアップされます。ゲームは終了していますか？')))return;
  const r=await post('/api/backup-restore',{id:b.id});
  alert(r.error?(t('エラー: ')+r.error):(t('復元完了\n復元前のセーブのバックアップ: ')+r.backup));
  if(!r.error){showBackups();refresh();}
}
async function deleteBackupIdx(i){
  const b=window._backups[i]; if(!b)return;
  if(!confirm(t('バックアップ「')+b.name+t('」を削除しますか？')))return;
  const r=await post('/api/backup-delete',{id:b.id});
  if(r.error)alert(t('エラー: ')+r.error);
  showBackups();
}
// v1.0.34: 静的UIの翻訳と言語セレクタの現在値表示を初期化時に行う。
// v1.0.32/v1.0.33 では applyStaticI18n が未呼び出しで、言語を切り替えても
// 静的UIが日本語のままでセレクタも日本語表示に戻って見えた。
applyStaticI18n();
applyView();
applySections();

refresh();

// v1.0.25: Check Update
let pendingUpdate=null;
async function checkUpdate(){
  const st=document.getElementById('updateStatus'); st.textContent=t('更新を確認中…');
  try{
    const r=await (await fetch('/api/check-update')).json();
    if(r.error){ st.textContent=r.error; return; }
    if(r.updateAvailable){
      pendingUpdate=r;
      st.innerHTML=t('新しいバージョン ')+esc(r.latest)+t(' があります（現在 ')+esc(r.current)+t('） <button onclick="downloadUpdate()">上書き更新</button>');
    } else { st.textContent=t('最新バージョンです（')+r.current+'）'; }
  }catch(e){ st.textContent=t('更新確認に失敗しました: ')+e; }
}
async function downloadUpdate(){
  if(!pendingUpdate) return;
  const st=document.getElementById('updateStatus'); st.textContent=t('ダウンロード中…');
  const r=await (await fetch('/api/download-update',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({assetId:pendingUpdate.assetId,assetName:pendingUpdate.assetName})})).json();
  if(r.error){ st.textContent=t('更新失敗: ')+r.error; return; }
  if(r.replaced){ st.innerHTML=t('更新完了: ')+esc(r.path)+t(' を上書きしました <button onclick="restartUpdate()">再起動</button>'); }
  else { st.textContent=t('ダウンロード完了: ')+r.path+t('（解凍して新しいEXEを使ってください）'); }
}
async function restartUpdate(){
  const st=document.getElementById('updateStatus'); st.textContent=t('再起動中…新しい画面が開きます');
  try{ await fetch('/api/restart-update',{method:'POST'}); }catch(e){}
}
</script></body></html>`

type Diorama struct {
	Name  string `json:"name"`
	Index int    `json:"index"`
	BG    string `json:"bg"`
	Saved string `json:"saved"`
	Thumb string `json:"thumb,omitempty"`
	start int
	end   int
	tail  int
}

// ジオラマレコード開始: [04 00 00 00][FString名][件数][0または3]
// 先頭オブジェクトはKIT504等のキットの場合もMAP90_Void等の
// マップの場合もあるため、KIT固定では検出できない（v1.0.30）。
func isDioramaRecordStart(data []byte, pos int) bool {
	if pos < 0 || pos+16 > len(data) || i32(data, pos) != 4 {
		return false
	}
	n := int(i32(data, pos+4))
	if n < 5 || n > 64 || pos+8+n+8 > len(data) {
		return false
	}
	for _, c := range data[pos+8 : pos+8+n-1] {
		if c < 0x21 || c > 0x7e {
			return false
		}
	}
	if data[pos+8+n-1] != 0 {
		return false
	}
	cnt := i32(data, pos+8+n)
	kind := i32(data, pos+12+n)
	return cnt >= 0 && cnt < 100000 && (kind == 0 || kind == 3)
}

func scanDioramas(path string) []Diorama {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []Diorama
	for i := 0; i+16 < len(data); i++ {
		if !bytes.HasPrefix(data[i:], []byte("BP_SM_D_OBJ")) {
			continue
		}
		// ヘッダ: [index][timestamp][bg FString]... 文字列の4バイト前が長さ
		hdr := i - 16
		if hdr < 0 {
			continue
		}
		when := ticksToStr(i64(data, hdr+4))
		end := i
		for end < len(data) && data[end] != 0 {
			end++
		}
		d := Diorama{Index: i32(data, hdr), BG: string(data[i:end]), Saved: when, start: hdr, tail: hdr}
		if nm, _, ok := fstringName(data, end+1); ok {
			d.Name = nm
		}
		// ジオラマ内サブオブジェクト（BP_SM_D_OBJ506_WaterBox等）の誤検出を除く:
		// 本物はスロット番号0〜9・日時が妥当・名前がある（v1.0.29）
		ticks := i64(data, hdr+4)
		if d.Index < 0 || d.Index > 9 || d.Name == "" ||
			ticks < 637000000000000000 || ticks > 660000000000000000 {
			continue
		}
		out = append(out, d)
	}
	// レコード境界: セクションは [version=2][count] の後にレコードが
	// 連続し、各レコードは [オブジェクト群][尾部ヘッダ+テキスト設定]。
	// 次レコード開始は、前の尾部より後で最初に現れるレコード開始
	// パターン。最後のレコードは設計図セクション手前のトレーラまで。
	bpStart := len(data)
	if sec, err := locateSection(data); err == nil {
		bpStart = sec.CountOff - 4 - 28
	}
	if len(out) == 0 {
		return out
	}
	starts := make([]int, len(out))
	// 先頭レコード開始 = セクションヘッダ [2][count] の直後
	for i := 0; i+8 < out[0].tail; i++ {
		if i32(data, i) == 2 && int(i32(data, i+4)) == len(out) && isDioramaRecordStart(data, i+8) {
			starts[0] = i + 8
		}
	}
	for i := 1; i < len(out); i++ {
		for pos := out[i-1].tail + 1; pos < out[i].tail; pos++ {
			if isDioramaRecordStart(data, pos) {
				starts[i] = pos
				break
			}
		}
	}
	for i := range out {
		out[i].start = starts[i]
		if i+1 < len(out) {
			out[i].end = starts[i+1]
		} else {
			out[i].end = bpStart
		}
	}
	return out
}

func saveEntries(path string) []Entry {
	data, err := os.ReadFile(path)
	if err != nil {
		logErrorf("セーブ読込失敗 path=%s err=%v", path, err)
		return []Entry{}
	}
	sec, diag, err := locateSectionDiag(data)
	if err != nil {
		logErrorf("セーブパース失敗 path=%s %s err=%v", path, diag, err)
		return []Entry{}
	}
	logInfof("セーブパース成功 path=%s サイズ=%d %s", path, len(data), diag)
	out := make([]Entry, len(sec.Records))
	parallelFor(len(sec.Records), func(idx int) {
		rec := sec.Records[idx]
		raw := data[rec.Start:rec.End]
		e := Entry{Name: rec.Name, Saved: ticksToStr(rec.Ticks), Size: len(raw)}
		applyDetail(&e, raw, false)
		out[idx] = e
	})
	return out
}

type LibDiorama struct {
	File  string `json:"file"`
	Name  string `json:"name"`
	Saved string `json:"saved"`
	Size  int    `json:"size"`
	Added int64  `json:"added"`
	Thumb string `json:"thumb,omitempty"`
}

func libDioramas(folder string) []LibDiorama {
	files, _ := filepath.Glob(filepath.Join(folder, "*.gb4dio"))
	out := []LibDiorama{}
	for _, f := range files {
		item := LibDiorama{File: filepath.Base(f)}
		if st, err := os.Stat(f); err == nil {
			item.Added = st.ModTime().Unix()
			item.Size = int(st.Size())
		}
		if raw, err := os.ReadFile(f); err == nil {
			// v1.0.45: 先頭の BP_SM_D_OBJ はサブオブジェクトの場合が
			// あり、そこから名前を拾うと空／誤った名前になる。
			// スロット番号・日時・名前で検証した尾部ヘッダを使う。
			if hdr := findValidatedDioramaTail(raw); hdr >= 0 {
				item.Saved = ticksToStr(i64(raw, hdr+4))
				bi := hdr + 16
				end := bi
				for end < len(raw) && raw[end] != 0 {
					end++
				}
				if nm, _, ok := fstringName(raw, end+1); ok {
					item.Name = nm
				}
			}
		}
		out = append(out, item)
	}
	return out
}

func mergeLibraryFrom(dst, src string) {
	if src == "" || src == dst {
		return
	}
	deleted := loadDeletedLibraryFiles(dst)
	for _, pat := range []string{"*.gb4bp", "*.gb4dio"} {
		files, _ := filepath.Glob(filepath.Join(src, pat))
		for _, f := range files {
			if deleted[filepath.Base(f)] {
				continue // 削除済み項目は旧フォルダから復活させない
			}
			target := filepath.Join(dst, filepath.Base(f))
			if _, err := os.Stat(target); err == nil {
				continue
			}
			if raw, err := os.ReadFile(f); err == nil {
				os.WriteFile(target, raw, 0o644)
			}
		}
	}
}

func serve(lib Library) error {
	cleanupOldBackups(lib.Folder)
	mux := http.NewServeMux()
	registerBackupHandlers(mux, lib)
	registerUpdateHandlers(mux)
	registerBulkHandlers(mux, lib)
	registerLogHandlers(mux)
	registerLanguageHandler(mux)
	registerDLCFlagHandlers(mux, lib)
	registerSortHandlers(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		html := strings.Replace(indexHTML, "__VERSION__", appVersion, 1)
		html = strings.ReplaceAll(html, "__LANG__", getLang())
		html = strings.Replace(html, "__I18N_JSON__", i18nJSONForJS(), 1)
		io.WriteString(w, html)
	})
	mux.HandleFunc("/api/upload-csv", func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil || len(data) == 0 {
			json.NewEncoder(w).Encode(map[string]any{"error": tr("CSVファイルが空です")})
			return
		}
		dest := filepath.Join(filepath.Dir(configPath()), "part_names.csv")
		os.MkdirAll(filepath.Dir(dest), 0o755)
		if err := os.WriteFile(dest, data, 0o644); err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		if err := saveCSVFolder(dest); err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		partNames = loadPartNames()
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "csvFolder": dest})
	})
	mux.HandleFunc("/api/pick-csv", func(w http.ResponseWriter, r *http.Request) {
		// Windows標準ダイアログでCSVを選ばせ、元のパスを参照先として保存する
		if runtime.GOOS != "windows" {
			json.NewEncoder(w).Encode(map[string]any{"error": tr("Windows以外では使えません")})
			return
		}
		initDir := ""
		if csvFolder != "" {
			if strings.HasSuffix(strings.ToLower(csvFolder), ".csv") {
				initDir = filepath.Dir(csvFolder)
			} else {
				initDir = csvFolder
			}
		}
		script := "Add-Type -AssemblyName System.Windows.Forms;" +
			"$d=New-Object System.Windows.Forms.OpenFileDialog;" +
			"$d.Title='" + tr("part_names.csv を選択") + "';" +
			"$d.Filter='CSV (*.csv)|*.csv|All files (*.*)|*.*';" +
			"$d.FileName='part_names.csv';"
		if initDir != "" {
			script += "$d.InitialDirectory='" + strings.ReplaceAll(initDir, "'", "''") + "';"
		}
		script += "if($d.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK){[Console]::Out.Write($d.FileName)}"
		out, err := exec.Command("powershell", "-STA", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", script).Output()
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		path := strings.TrimSpace(string(out))
		if path == "" {
			json.NewEncoder(w).Encode(map[string]any{"cancelled": true})
			return
		}
		if err := saveCSVFolder(path); err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		partNames = loadPartNames()
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "csvFolder": path})
	})
	mux.HandleFunc("/api/csv-folder", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Folder string }
		json.NewDecoder(r.Body).Decode(&req)
		if err := saveCSVFolder(strings.TrimSpace(req.Folder)); err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		partNames = loadPartNames()
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "csvFolder": csvFolder})
	})
	mux.HandleFunc("/api/entries", func(w http.ResponseWriter, r *http.Request) {
		partNames = loadPartNames()
		entries, err := lib.entries(true)
		if err != nil {
			logErrorf("ライブラリ読込失敗 folder=%s err=%v", lib.Folder, err)
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		logInfof("一覧更新: ライブラリ設計図%d件 CSV読込%d件(%v) 読み飛ばし=%d(%s) 名前が異なる重複上書き=%d", len(entries), csvLoadedCount, csvLoadedFiles, csvSkippedCount, csvBreakdownString(csvSkippedByCode), csvOverwriteDiffCount)
		json.NewEncoder(w).Encode(map[string]any{
			"entries": entries, "saveEntries": saveEntries(defaultSavePath()), "savePath": defaultSavePath(), "current": currentMachineEntry(defaultSavePath()),
			"libraryPath": lib.Folder, "version": appVersion, "csvFolder": csvFolder,
			"csvFiles": csvLoadedFiles, "csvCount": csvLoadedCount, "csvCounts": csvLoadedCounts,
			"csvSkipped": csvSkippedCount, "csvSkippedByCode": csvSkippedByCode, "csvOverwriteDiffs": csvOverwriteDiffCount,
			"language": getLang(), "sort": sortState(),
			"dioramas":         scanDioramas(defaultSavePath()),
			"libDioramas":      libDioramas(lib.Folder),
			"saveWriteBlocked": saveWriteBlockReason(defaultSavePath()) != "", "saveWriteReason": saveWriteBlockReason(defaultSavePath())})
	})
	mux.HandleFunc("/api/game-status", func(w http.ResponseWriter, r *http.Request) {
		reason := saveWriteBlockReason(defaultSavePath())
		json.NewEncoder(w).Encode(map[string]any{
			"gameRunning": gameRunning(), "saveWriteBlocked": reason != "", "reason": reason})
	})
	mux.HandleFunc("/api/import", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ SavePath string }
		json.NewDecoder(r.Body).Decode(&req)
		added, skipped, err := lib.importFromSave(req.SavePath)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"added": added, "skipped": skipped})
	})
	mux.HandleFunc("/api/export", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SavePath  string
			Files     []string
			GuidRemap *bool `json:"guidRemap"`
		}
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
		res, err := lib.exportToSaveGUID(target, req.Files, req.GuidRemap)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"backup": res.Backup, "summary": res.Summary,
			"mismatch": res.Mismatch, "needsConfirm": res.NeedsConfirm,
		})
	})
	mux.HandleFunc("/api/delete", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ File string }
		json.NewDecoder(r.Body).Decode(&req)
		err := deleteLibraryFile(lib.Folder, req.File)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	mux.HandleFunc("/api/diorama-export", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Index int }
		json.NewDecoder(r.Body).Decode(&req)
		data, err := os.ReadFile(defaultSavePath())
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		for _, d := range scanDioramas(defaultSavePath()) {
			if d.Index == req.Index && d.start > 0 && d.end > d.start {
				os.MkdirAll(lib.Folder, 0o755)
				name := fmt.Sprintf("diorama_%d_%s.gb4dio", d.Index+1, time.Now().Format("20060102_150405"))
				os.WriteFile(filepath.Join(lib.Folder, name), data[d.start:d.end], 0o644)
				clearDeletedLibraryFile(lib.Folder, name)
				json.NewEncoder(w).Encode(map[string]any{"file": name})
				return
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"error": tr("ジオラマが見つかりませんでした")})
	})
	mux.HandleFunc("/api/import-one", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Index int }
		json.NewDecoder(r.Body).Decode(&req)
		data, err := os.ReadFile(defaultSavePath())
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		sec, err := locateSection(data)
		if err != nil || req.Index < 0 || req.Index >= len(sec.Records) {
			json.NewEncoder(w).Encode(map[string]any{"error": tr("設計図が見つかりませんでした")})
			return
		}
		rec := sec.Records[req.Index]
		raw := data[rec.Start:rec.End]
		os.MkdirAll(lib.Folder, 0o755)
		path := filepath.Join(lib.Folder, normalizedHash(raw)+".gb4bp")
		if _, err := os.Stat(path); err != nil {
			os.WriteFile(path, raw, 0o644)
		}
		clearDeletedLibraryFile(lib.Folder, filepath.Base(path))
		json.NewEncoder(w).Encode(map[string]any{"name": rec.Name})
	})
	mux.HandleFunc("/api/delete-save-blueprint", func(w http.ResponseWriter, r *http.Request) {
		if guardSaveWrite(w, defaultSavePath()) {
			return
		}
		saveWriteMu.Lock()
		defer saveWriteMu.Unlock()
		var req struct{ Index int }
		json.NewDecoder(r.Body).Decode(&req)
		data, err := os.ReadFile(defaultSavePath())
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		sec, diag, err := locateSectionDiag(data)
		if err != nil {
			logErrorf("セーブ内設計図削除: セクション検出失敗 %s err=%v", diag, err)
			json.NewEncoder(w).Encode(map[string]any{"error": tr("設計図が見つかりませんでした")})
			return
		}
		out, removed, err := buildDeletedSave(data, sec, req.Index)
		if err != nil {
			logErrorf("セーブ内設計図削除: %v", err)
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		backup, err := createSaveBackup(lib.Folder, data, "設計図削除")
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": tr("バックアップに失敗しました: ") + err.Error()})
			return
		}
		if err := writeFileAtomic(defaultSavePath(), out); err != nil {
			logErrorf("セーブ内設計図削除: 書込失敗 err=%v", err)
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		logInfof("セーブ内設計図削除完了: スロット%d「%s」 残り%d件 バックアップ=%s", removed.Index, removed.Name, len(sec.Records)-1, filepath.Base(backup))
		json.NewEncoder(w).Encode(map[string]any{"backup": backup})
	})
	mux.HandleFunc("/api/delete-save-diorama", func(w http.ResponseWriter, r *http.Request) {
		if guardSaveWrite(w, defaultSavePath()) {
			return
		}
		saveWriteMu.Lock()
		defer saveWriteMu.Unlock()
		var req struct{ Index int }
		json.NewDecoder(r.Body).Decode(&req)
		data, err := os.ReadFile(defaultSavePath())
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		dios := scanDioramas(defaultSavePath())
		var target *Diorama
		for i := range dios {
			if dios[i].Index == req.Index {
				target = &dios[i]
			}
		}
		if target == nil || target.start <= 0 || target.end <= target.start {
			json.NewEncoder(w).Encode(map[string]any{"error": tr("ジオラマが見つかりませんでした")})
			return
		}
		out := append(append([]byte{}, data[:target.start]...), data[target.end:]...)
		// 件数を減らし、残りの番号を詰め直す
		if len(dios) > 0 {
			cntOff := dios[0].start - 4
			binary.LittleEndian.PutUint32(out[cntOff:], uint32(len(dios)-1))
		}
		// 再スキャンして番号を振り直す
		tmp := defaultSavePath() + ".tmp"
		os.WriteFile(tmp, out, 0o644)
		rest := scanDioramas(tmp)
		os.Remove(tmp)
		for i, d := range rest {
			if d.tail >= 0 && d.tail+4 <= len(out) {
				binary.LittleEndian.PutUint32(out[d.tail:], uint32(i))
			}
		}
		backup, err := createSaveBackup(lib.Folder, data, "ジオラマ削除")
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": tr("バックアップに失敗しました: ") + err.Error()})
			return
		}
		if err := writeFileAtomic(defaultSavePath(), out); err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"backup": backup})
	})
	mux.HandleFunc("/api/diorama-delete", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ File string }
		json.NewDecoder(r.Body).Decode(&req)
		err := deleteLibraryFile(lib.Folder, req.File)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	mux.HandleFunc("/api/diorama-import", func(w http.ResponseWriter, r *http.Request) {
		if guardSaveWrite(w, defaultSavePath()) {
			return
		}
		saveWriteMu.Lock()
		defer saveWriteMu.Unlock()
		var req struct{ File string }
		json.NewDecoder(r.Body).Decode(&req)
		raw, err := os.ReadFile(filepath.Join(lib.Folder, filepath.Base(req.File)))
		if err != nil || len(raw) < 16 {
			json.NewEncoder(w).Encode(map[string]any{"error": tr("ジオラマファイルが読めませんでした")})
			return
		}
		if len(raw) < 1000 {
			json.NewEncoder(w).Encode(map[string]any{"error": tr("古い形式のジオラマファイルです。v21でライブラリに保存し直してください")})
			return
		}
		bi := findValidatedDioramaTail(raw)
		if bi < 0 {
			json.NewEncoder(w).Encode(map[string]any{"error": tr("ジオラマファイルが壊れています")})
			return
		}
		data, err := os.ReadFile(defaultSavePath())
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		dios := scanDioramas(defaultSavePath())
		if len(dios) == 0 {
			json.NewEncoder(w).Encode(map[string]any{"error": tr("セーブ内にジオラマがありません。先にゲーム内で1つ作ってください")})
			return
		}
		if len(dios)+1 > 10 {
			json.NewEncoder(w).Encode(map[string]any{"error": tr("ジオラマスロットが足りません（セーブ内10件、上限10件）。先にあと1件分削除してください")})
			return
		}
		// ジオラマも欠番があり得るため、件数ではなく空き番号を割り当てる
		usedDio := map[int]bool{}
		for _, d := range dios {
			usedDio[d.Index] = true
		}
		freeDio := 0
		for usedDio[freeDio] {
			freeDio++
		}
		raw2 := append([]byte{}, raw...)
		binary.LittleEndian.PutUint32(raw2[bi:], uint32(freeDio))
		last := dios[len(dios)-1]
		data2 := append([]byte{}, data...)
		cntOff := dios[0].start - 4
		binary.LittleEndian.PutUint32(data2[cntOff:], uint32(len(dios)+1))
		ins := last.end
		out := append(append(append([]byte{}, data2[:ins]...), raw2...), data2[ins:]...)
		// 書込前に再パース検証（設計図セクション＋ジオラマ件数）
		if _, diag, err := locateSectionDiag(out); err != nil {
			logErrorf("ジオラマ書き戻し: 検証失敗 %s err=%v", diag, err)
			json.NewEncoder(w).Encode(map[string]any{"error": tr("検証失敗: ") + err.Error()})
			return
		}
		backup, err := createSaveBackup(lib.Folder, data, "ジオラマ書き戻し")
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": tr("バックアップに失敗しました: ") + err.Error()})
			return
		}
		if err := writeFileAtomic(defaultSavePath(), out); err != nil {
			logErrorf("ジオラマ書き戻し: 書込失敗 err=%v", err)
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		logInfof("ジオラマ書き戻し完了: file=%s スロット割当=%d セーブ内%d件 バックアップ=%s", filepath.Base(req.File), freeDio, len(dios)+1, filepath.Base(backup))
		json.NewEncoder(w).Encode(map[string]any{"backup": backup})
	})
	mux.HandleFunc("/api/duplicate", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ File string }
		json.NewDecoder(r.Body).Decode(&req)
		newFile, newName, err := lib.duplicate(req.File)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "file": newFile, "name": newName})
	})
	mux.HandleFunc("/api/edit", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			File  string
			Name  string
			Edits map[string]string
		}
		json.NewDecoder(r.Body).Decode(&req)
		if err := lib.edit(req.File, req.Name, req.Edits); err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})
	// 「現在の機体をライブラリに保存」と現在の機体のシェアは一時停止中
	// （v1037.go、v1.0.39でセーブ内/ライブラリ設計図のシェアと
	// シェア取り込みは復帰）。UI無効化に加え、ここでも拒否する。
	mux.HandleFunc("/api/current-save", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"error": suspendedError(currentSaveSuspendedMsg).Error()})
	})
	mux.HandleFunc("/api/share-export", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Current bool
			Index   *int
			File    string
		}
		json.NewDecoder(r.Body).Decode(&req)
		var code, name string
		var err error
		switch {
		case req.Current:
			err = suspendedError(currentShareSuspendedMsg)
		case req.File != "":
			if originBlocksWriteBack(filepath.Join(lib.Folder, filepath.Base(req.File))) {
				err = suspendedError(currentShareSuspendedMsg)
			} else {
				code, name, err = lib.shareExport(req.File)
			}
		case req.Index != nil:
			code, name, err = shareExportSave(defaultSavePath(), *req.Index)
		default:
			err = suspendedError(currentShareSuspendedMsg)
		}
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"code": code, "name": name})
	})
	mux.HandleFunc("/api/share-import", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Code string
			Name string
		}
		json.NewDecoder(r.Body).Decode(&req)
		name, err := lib.shareImport(req.Code, req.Name)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "name": name})
	})
	mux.HandleFunc("/api/upload-save", func(w http.ResponseWriter, r *http.Request) {
		name := filepath.Base(r.URL.Query().Get("name"))
		if name == "" || name == "." {
			name = "GUNDAMBREAKER4.sav"
		}
		data, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		if sec, diag, err := locateSectionDiag(data); err != nil {
			logErrorf("セーブ選択(アップロード): セクション検出失敗 name=%s サイズ=%d %s err=%v", name, len(data), diag, err)
			json.NewEncoder(w).Encode(map[string]any{"error": tr("設計図セクションが見つかりません: ") + err.Error()})
			return
		} else {
			logInfof("セーブ選択(アップロード): name=%s サイズ=%d 設計図%d件 スロット番号=%v", name, len(data), len(sec.Records), sectionIndexes(sec))
		}
		dir := filepath.Join(os.TempDir(), "gb4lib")
		os.MkdirAll(dir, 0o755)
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o644); err != nil {
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"savePath": path})
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		logErrorf("サーバー起動失敗 err=%v", err)
		return err
	}
	url := "http://" + ln.Addr().String() + "/"
	fmt.Println(tr("ガンブレ4 設計図ライブラリ:"), url)
	fmt.Println(tr("このウィンドウを閉じると終了します。"))
	logInfof("UIサーバー開始 url=%s ライブラリ=%s セーブ=%s ログ=%s", url, lib.Folder, defaultSavePath(), currentLogPath())
	openBrowser(url)
	err = http.Serve(ln, mux)
	logInfof("UIサーバー終了 err=%v", err)
	return err
}

func openBrowser(url string) {
	switch runtime.GOOS {
	case "windows":
		exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		exec.Command("open", url).Start()
	default:
		exec.Command("xdg-open", url).Start()
	}
}

func main() {
	initLog()
	logInfof("起動 バージョン=%s OS=%s/%s 言語=%s 引数=%v", appVersion, runtime.GOOS, runtime.GOARCH, getLang(), os.Args[1:])
	defer logInfof("終了 バージョン=%s", appVersion)
	cleanupOldExe()
	exe, _ := os.Executable()
	lib := Library{Folder: filepath.Join(filepath.Dir(exe), "library")}
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		lib.Folder = filepath.Join(la, "GB4_Blueprint_Library", "library")
	}
	os.MkdirAll(lib.Folder, 0o755)
	mergeLibraryFrom(lib.Folder, filepath.Join(filepath.Dir(exe), "library"))
	if wd, err := os.Getwd(); err == nil {
		mergeLibraryFrom(lib.Folder, filepath.Join(wd, "library"))
	}
	// zipをTempに展開して実行した旧バージョンのライブラリも取り込む
	for _, pat := range []string{
		filepath.Join(os.TempDir(), "*", "library"),
		filepath.Join(os.TempDir(), "*", "*", "library"),
	} {
		dirs, _ := filepath.Glob(pat)
		for _, d := range dirs {
			mergeLibraryFrom(lib.Folder, d)
		}
	}
	if wd, err := os.Getwd(); err == nil && len(os.Args) > 1 && os.Args[1] == "--here" {
		lib.Folder = filepath.Join(wd, "library")
	}
	// CLIモード（テスト用）: list-save / import / list / export
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "--") {
		switch os.Args[1] {
		case "list-save":
			data, err := os.ReadFile(os.Args[2])
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			sec, diag, err := locateSectionDiag(data)
			if err != nil {
				logErrorf("list-save: セクション検出失敗 path=%s %s err=%v", os.Args[2], diag, err)
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			logInfof("list-save: path=%s %s", os.Args[2], diag)
			fmt.Printf(tr("設計図 %d件\n"), len(sec.Records))
			for _, r := range sec.Records {
				fmt.Printf("  [%2d] %s  %s\n", r.Index, r.Name, ticksToStr(r.Ticks))
			}
			return
		case "import":
			added, skipped, err := lib.importFromSave(os.Args[2])
			fmt.Println(tr("取り込み:"), added, tr("重複:"), skipped, tr("エラー:"), err)
			return
		case "list":
			entries, _ := lib.entries(false)
			fmt.Printf(tr("ライブラリ %d件\n"), len(entries))
			for i, e := range entries {
				fmt.Printf("  %3d. %s  %s\n", i, e.Name, e.Saved)
			}
			return
		}
	}
	if err := serve(lib); err != nil {
		fmt.Fprintln(os.Stderr, err)
		fmt.Println(tr("Enterキーで終了します"))
		fmt.Scanln()
		os.Exit(1)
	}
}
