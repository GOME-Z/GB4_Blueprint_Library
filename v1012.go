package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// ---- 校正済み換算（2026-12-22 サンプル） ----

var emissivePoints = [][2]float64{{0, 0}, {10, 1.0}, {20, 4.033}, {30, 10.521}, {40, 20}, {50, 31.555}, {60, 45.829}, {80, 90}, {100, 200}}
var bpScalePoints = [][2]float64{{-100, 0.7333}, {-50, 0.8479}, {0, 1.0}, {50, 1.1979}, {100, 1.4333}}
var mainScalePoints = [][2]float64{{-100, 0.85}, {-50, 0.925}, {0, 1.0}, {50, 1.078}, {100, 1.156}}

// points: [設定値, 内部値] の昇順。内部値→設定値
func interpInverse(points [][2]float64, internal float64) float64 {
	if internal <= points[0][1] {
		// 最初の区間の傾きで外挿（下限で止める）
		if internal < points[0][1] {
			return points[0][0]
		}
		return points[0][0]
	}
	for i := 1; i < len(points); i++ {
		if internal <= points[i][1] {
			x0, y0 := points[i-1][0], points[i-1][1]
			x1, y1 := points[i][0], points[i][1]
			if y1 == y0 {
				return x0
			}
			return x0 + (internal-y0)*(x1-x0)/(y1-y0)
		}
	}
	return points[len(points)-1][0]
}

// 設定値→内部値
func interpForward(points [][2]float64, setting float64) float64 {
	if setting <= points[0][0] {
		return points[0][1]
	}
	for i := 1; i < len(points); i++ {
		if setting <= points[i][0] {
			x0, y0 := points[i-1][0], points[i-1][1]
			x1, y1 := points[i][0], points[i][1]
			return y0 + (setting-x0)*(y1-y0)/(x1-x0)
		}
	}
	return points[len(points)-1][1]
}

func emissiveGame(internal float64) float64 { return interpInverse(emissivePoints, internal) }
func tilingGame(internal float64) float64 {
	v := (internal - 0.08) / 0.046
	if v < 0 {
		v = 0
	}
	return v
}
func tilingInternal(setting float64) float64 { return 0.08 + 0.046*setting }

func f32at(b []byte, off int) float64 {
	return float64(math.Float32frombits(binary.LittleEndian.Uint32(b[off:])))
}
func putF32(b []byte, off int, v float64) {
	binary.LittleEndian.PutUint32(b[off:], math.Float32bits(float32(v)))
}

// ---- 追加詳細表示 ----

var decalRe = regexp.MustCompile(`DECAL_[0-9]+`)

// 末尾フラグ: motion_ 文字列の16バイト前から4バイト
// [バックパックVISIBILITY(1=OFF)] [盾ATTACH(2=OFF)] [FORM(5=SD)] [MOVE(2=飛行)]
func tailFlags(raw []byte) (flags []byte, off int, ok bool) {
	i := bytes.Index(raw, []byte("motion_"))
	if i < 16 {
		return nil, 0, false
	}
	off = i - 12
	return raw[off : off+4], off, true
}

func flagsDisplay(raw []byte) string {
	f, _, ok := tailFlags(raw)
	if !ok {
		return ""
	}
	bp := "ON"
	if f[0] == 1 {
		bp = "OFF"
	} else if f[0] != 0 {
		bp = fmt.Sprintf(tr("コード%d"), f[0])
	}
	sh := "ON"
	if f[1] == 2 {
		sh = "OFF"
	} else if f[1] != 0 {
		sh = fmt.Sprintf(tr("コード%d"), f[1])
	}
	form := tr("ノーマル")
	if f[2] == 5 {
		form = "SD"
	} else if f[2] != 0 && f[2] != 2 {
		form = fmt.Sprintf(tr("コード%d"), f[2])
	}
	move := tr("ノーマル")
	if f[3] == 2 {
		move = tr("飛行")
	} else if f[3] != 0 {
		move = fmt.Sprintf(tr("コード%d"), f[3])
	}
	return fmt.Sprintf(tr("ボディFORM: %s ／ レッグMOVE: %s ／ バックパックVISIBILITY: %s ／ 盾ATTACH: %s"), form, move, bp, sh)
}

// ウェザリングブロック探索: [色3][濃度][粒状感f][チッピング強度f][質感コード4]
// [0.1f][?][?][?][?][足元f][スクラッチf][ウォッシングf][ダメージf][6][1.0f][0.3f]
func findWeathering(raw []byte, start, end int) int {
	for i := start; i+64 <= end && i+64 <= len(raw); i++ {
		if i32(raw, i+52) != 6 {
			continue
		}
		// +16 はチッピング質感で変わる（0.02〜0.75）。固定値で判定しない。
		if v16 := f32at(raw, i+16); v16 < 0 || v16 > 1 {
			continue
		}
		if math.Abs(f32at(raw, i+56)-1.0) > 0.001 || math.Abs(f32at(raw, i+60)-0.3) > 0.001 {
			continue
		}
		grain, chip := f32at(raw, i+4), f32at(raw, i+8)
		if grain < 0 || grain > 1 || chip < 0 || chip > 1 {
			continue
		}
		ok := true
		for _, o := range []int{36, 40, 44, 48} {
			v := f32at(raw, i+o)
			if v < 0 || v > 1 {
				ok = false
			}
		}
		if ok {
			return i
		}
	}
	return -1
}

func weatheringDisplay(raw []byte, off int) string {
	return fmt.Sprintf(tr("エアブラシ #%02X%02X%02X 濃度%d ／ 粒状感%.0f ／ チッピング強度%.0f 質感 %s ／ 足元汚し%.0f ／ ウォッシング%.0f ／ スクラッチ%.0f ／ ダメージ%.0f"),
		raw[off], raw[off+1], raw[off+2], raw[off+3],
		f32at(raw, off+4)*100, f32at(raw, off+8)*100,
		chippingName(raw[off+12:off+16]),
		f32at(raw, off+36)*100, f32at(raw, off+44)*100, f32at(raw, off+40)*100, f32at(raw, off+48)*100)
}

// デカール表示（判明分のみ。詳細は v1016.go の decalDisplay）
func decalInfo(raw []byte) (lines []string, colorOff int) {
	return decalDisplay(raw), -1
}

// ビルダーズパーツの色枠（スロット）検出。
// サンプル確認（2026-12-22）: 色枠数はパーツごとに異なり3〜6枠。
// 枠ごとに独立した色を持つ（例 BpHG_Lrw055L は4枠で色が全部違う、
// BpHG_Lrw054 は6枠）。枠の間隔はパターンなし232バイト、
// パターンありはテクスチャ名の長さで変わる（268/272等）。
type bpBlock struct {
	id       string
	tab      string // タブ名は BP1〜BP8 のみ（v1.0.35。パーツ名はタブ内のみ）
	name     string // パーツ名（タブ内表示・デカール所属表示用）
	start    int    // パーツIDのオフセット
	slotOffs []int
	stride   int
}

func validPaintSlot(raw []byte, off int) bool {
	if off+24 > len(raw) || raw[off+3] != 100 || i32(raw, off+8) != 1 {
		return false
	}
	rough, metal := f32at(raw, off+4), f32at(raw, off+12)
	return rough >= 0 && rough <= 1 && metal >= 0 && metal <= 1
}

func bpBlocks(raw []byte) []bpBlock {
	var out []bpBlock
	bpIndex := 0
	lastStart := -100000
	for _, loc := range partIDMatches(raw) {
		if len(out) >= 8 {
			break // ビルダーズパーツは最大8個
		}
		id := string(raw[loc[0]:loc[1]])
		// 同一IDのBPが複数装着されることがある（例: BpHG_Dco002×8）ため
		// IDで重複除去しない。近すぎる出現は同一ブロック内の参照として除く。
		if !strings.HasPrefix(id, "BpHG_") || loc[0]-lastStart < 500 {
			continue
		}
		if !validPaintSlot(raw, loc[0]+len(id)+6) {
			continue
		}
		lastStart = loc[0]
		bpIndex++
		paintOff := loc[0] + len(id) + 6
		// 2枠目の位置から間隔を決める
		stride := 232
		for cand := 200; cand < 400; cand++ {
			if validPaintSlot(raw, paintOff+cand) {
				stride = cand
				break
			}
		}
		var slots []int
		for k := 0; k < 6; k++ {
			o := paintOff + k*stride
			if o > paintOff+1800 || !validPaintSlot(raw, o) {
				break
			}
			slots = append(slots, o)
		}
		name := id
		if n, ok := partNameFor(id); ok {
			name = n
		}
		out = append(out, bpBlock{id: id, tab: fmt.Sprintf("BP%d", bpIndex), name: name,
			start: loc[0], slotOffs: slots, stride: stride})
	}
	return out
}

// ビルダーズパーツのペイント詳細（色枠ごと）
// 形式: タブ名|色分けN|#色|メタリック|ラフネス|#パネルライン|濃度|パターン情報
func bpPaintDisplay(raw []byte) []string {
	var out []string
	for _, bp := range bpBlocks(raw) {
		for k, off := range bp.slotOffs {
			rough := f32at(raw, off+4)
			metal := f32at(raw, off+12)
			line := fmt.Sprintf(tr("%s|色分け%d|#%02X%02X%02X|%d|%d|#%02X%02X%02X|%d"),
				bp.tab, k+1, raw[off], raw[off+1], raw[off+2],
				int(metal*100+0.5), int(rough*100+0.5),
				raw[off+20], raw[off+21], raw[off+22], raw[off+23])
			end := off + bp.stride
			if end > len(raw) {
				end = len(raw)
			}
			seg := raw[off:end]
			pat := ""
			if ci := bytes.Index(seg, []byte("_col")); ci > 0 {
				pat = patternInfo(seg[ci:])
			}
			line += "|" + pat
			out = append(out, line)
		}
	}
	return out
}

func extraDetail(raw []byte) (bpPaint, weather, decal []string, flags string) {
	bpPaint = bpPaintDisplay(raw)
	decal, _ = decalInfo(raw)
	flags = flagsDisplay(raw)
	// メインパーツごとのウェザリング（メイン6件を出現順に）
	for _, b := range partBlocks(raw) {
		if b.mainIdx < 0 {
			continue
		}
		if off := findWeathering(raw, b.start, b.end); off >= 0 {
			// 完全デフォルトでも表示する（v1.0.18）
			weather = append(weather, b.label+" "+weatheringDisplay(raw, off))
		}
	}
	return
}

// ---- 編集フィールド ----

type EditOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}
type EditField struct {
	ID      string       `json:"id"`
	Label   string       `json:"label"`
	Tab     string       `json:"tab,omitempty"` // 指定時はこのタブに表示（BP用。ラベルにIDを含めないため）
	Type    string       `json:"type"`          // color / number / select
	Value   string       `json:"value"`
	Min     float64      `json:"min"`
	Max     float64      `json:"max"`
	Options []EditOption `json:"options,omitempty"`
	offsets []int
	kind    string // color, byte, float100, emissive, tiling, angle100
}

func collectEditFields(raw []byte) []EditField {
	var fields []EditField
	curTab := ""
	add := func(label, typ, kind string, offsets []int, value string, min, max float64) {
		fields = append(fields, EditField{
			ID: fmt.Sprintf("f%d", len(fields)), Label: label, Tab: curTab, Type: typ, kind: kind,
			offsets: offsets, Value: value, Min: min, Max: max})
	}
	colorVal := func(off int) string { return fmt.Sprintf("#%02X%02X%02X", raw[off], raw[off+1], raw[off+2]) }
	numVal := func(v float64) string { return fmt.Sprintf("%.0f", v) }

	// パターン編集フィールド（segOff = パターンセグメント開始、replicas = 複製オフセット差分）
	addPattern := func(prefix string, segOff int, seg []byte, replicas []int) {
		ni := bytes.Index(seg, []byte("_nor\x00"))
		if ni < 0 {
			return
		}
		base := ni + 9
		cols := base + 4
		if cols+92 > len(seg) {
			return
		}
		offs := func(rel int) []int {
			var o []int
			for _, r := range replicas {
				o = append(o, segOff+rel+r)
			}
			return o
		}
		add(prefix+tr(" ノーマル強度"), "number", "float100", offs(base), numVal(f32at(seg, base)*100), 0, 100)
		for k := 0; k < 3; k++ {
			co := cols + k*4
			add(fmt.Sprintf(tr("%s パターン色%d"), prefix, k+1), "color", "color", offs(co), colorVal(segOff+co), 0, 0)
			add(fmt.Sprintf(tr("%s パターン色%d 濃度"), prefix, k+1), "number", "byte", offs(co+3), fmt.Sprintf("%d", seg[co+3]), 0, 100)
			add(fmt.Sprintf(tr("%s パターン色%d エミッシブ"), prefix, k+1), "number", "emissive", offs(cols+60+k*4), numVal(emissiveGame(f32at(seg, cols+60+k*4))), 0, 100)
			add(fmt.Sprintf(tr("%s パターン色%d ラフネス"), prefix, k+1), "number", "float100", offs(cols+12+k*8), numVal(f32at(seg, cols+12+k*8)*100), 0, 100)
			ovVal := "0"
			if seg[cols+16+k*8] == 1 {
				ovVal = "1"
			}
			fields = append(fields, EditField{ID: fmt.Sprintf("f%d", len(fields)), Label: fmt.Sprintf(tr("%s パターン色%d 質感上書き"), prefix, k+1), Tab: curTab, Type: "select", kind: "byte",
				offsets: offs(cols + 16 + k*8), Value: ovVal, Options: []EditOption{{"0", "OFF"}, {"1", "ON"}}})
		}
		add(prefix+tr(" アングル"), "number", "float100", offs(cols+72), numVal(f32at(seg, cols+72)*100), -360, 360)
		add(prefix+tr(" タイリングX"), "number", "tiling", offs(cols+76), numVal(tilingGame(f32at(seg, cols+76))), 0, 100)
		add(prefix+tr(" タイリングY"), "number", "tiling", offs(cols+80), numVal(tilingGame(f32at(seg, cols+80))), 0, 100)
		add(prefix+tr(" 位置X"), "number", "float100", offs(cols+84), numVal(f32at(seg, cols+84)*100), -100, 100)
		add(prefix+tr(" 位置Y"), "number", "float100", offs(cols+88), numVal(f32at(seg, cols+88)*100), -100, 100)
	}
	addPaintSlot := func(prefix string, off int, replicas []int) {
		offs := func(rel int) []int {
			var o []int
			for _, r := range replicas {
				o = append(o, off+rel+r)
			}
			return o
		}
		add(prefix+tr(" 色"), "color", "color", offs(0), colorVal(off), 0, 0)
		add(prefix+tr(" メタリック"), "number", "float100", offs(12), numVal(f32at(raw, off+12)*100), 0, 100)
		add(prefix+tr(" ラフネス"), "number", "float100", offs(4), numVal(f32at(raw, off+4)*100), 0, 100)
		add(prefix+tr(" パネルライン色"), "color", "color", offs(20), colorVal(off+20), 0, 0)
		add(prefix+tr(" パネルライン濃度"), "number", "byte", offs(23), fmt.Sprintf("%d", raw[off+23]), 0, 100)
	}

	// メイン6＋武器（同一IDの重複も出現ごとに。末尾参照は含めない）
	for _, b := range partBlocks(raw) {
		end := b.end
		if end > b.start+4000 {
			end = b.start + 4000
		}
		label := b.editLabel
		for i := b.start; i+24 <= end; i++ {
			if raw[i+3] != 100 || i32(raw, i+8) != 1 {
				continue
			}
			rough, metal := f32at(raw, i+4), f32at(raw, i+12)
			if rough < 0 || rough > 1 || metal < 0 || metal > 1 {
				continue
			}
			stride := 232
			for cand := 200; cand < 400; cand++ {
				o := i + cand
				if o+24 <= end && raw[o+3] == 100 && i32(raw, o+8) == 1 {
					stride = cand
					break
				}
			}
			var slotOffs []int
			for k := 0; k < 6; k++ {
				o := i + k*stride
				if o+24 > end || raw[o+3] != 100 || i32(raw, o+8) != 1 {
					break
				}
				r2, m2 := f32at(raw, o+4), f32at(raw, o+12)
				if r2 < 0 || r2 > 1 || m2 < 0 || m2 > 1 {
					break
				}
				slotOffs = append(slotOffs, o)
				addPaintSlot(fmt.Sprintf(tr("%s 色分け%d"), label, k+1), o, []int{0})
			}
			// グロー
			for j := i + 24; j+16 <= end; j++ {
				if raw[j+3] != 100 {
					continue
				}
				em, gr, gm := f32at(raw, j+4), f32at(raw, j+8), f32at(raw, j+12)
				if em >= 0 && em < 1000 && gr >= 0 && gr <= 1 && gm >= 0 && gm <= 1 && (em > 0 || gm > 0) {
					add(label+tr(" グロー色"), "color", "color", []int{j}, colorVal(j), 0, 0)
					add(label+tr(" グロー エミッシブ"), "number", "emissive", []int{j + 4}, numVal(emissiveGame(em)), 0, 100)
					add(label+tr(" グロー メタリック"), "number", "float100", []int{j + 12}, numVal(gm*100), 0, 100)
					add(label+tr(" グロー ラフネス"), "number", "float100", []int{j + 8}, numVal(gr*100), 0, 100)
					break
				}
			}
			// パターン（スロットごと）
			seg := raw[b.start:end]
			var starts []int
			for off := 0; ; {
				j := bytes.Index(seg[off:], []byte("_col"))
				if j < 0 {
					break
				}
				p := off + j
				if p > 20 && bytes.Contains(seg[max(0, p-40):p], []byte("Pattern")) {
					if len(starts) == 0 || p-starts[len(starts)-1] > 100 {
						starts = append(starts, p)
					}
				}
				off = p + 4
			}
			for k := 0; k < len(slotOffs) && k < len(starts); k++ {
				se := len(seg)
				if k+1 < len(starts) {
					se = starts[k+1]
				}
				addPattern(fmt.Sprintf(tr("%s 色分け%dパターン"), label, k+1), b.start+starts[k], seg[starts[k]:se], []int{0})
			}
			// ウェザリング
			if b.mainIdx >= 0 {
				if off := findWeathering(raw, b.start, b.end); off >= 0 {
					add(label+tr(" ウェザリング エアブラシ色"), "color", "color", []int{off}, colorVal(off), 0, 0)
					add(label+tr(" ウェザリング エアブラシ濃度"), "number", "byte", []int{off + 3}, fmt.Sprintf("%d", raw[off+3]), 0, 100)
					add(label+tr(" ウェザリング 粒状感"), "number", "float100", []int{off + 4}, numVal(f32at(raw, off+4)*100), 0, 100)
					add(label+tr(" ウェザリング チッピング強度"), "number", "float100", []int{off + 8}, numVal(f32at(raw, off+8)*100), 0, 100)
					fields = append(fields, chippingEditField(len(fields), label+tr(" ウェザリング チッピング質感"), raw, off))
					add(label+tr(" ウェザリング 足元汚し"), "number", "float100", []int{off + 36}, numVal(f32at(raw, off+36)*100), 0, 100)
					add(label+tr(" ウェザリング ウォッシング"), "number", "float100", []int{off + 44}, numVal(f32at(raw, off+44)*100), 0, 100)
					add(label+tr(" ウェザリング スクラッチ"), "number", "float100", []int{off + 40}, numVal(f32at(raw, off+40)*100), 0, 100)
					add(label+tr(" ウェザリング ダメージ"), "number", "float100", []int{off + 48}, numVal(f32at(raw, off+48)*100), 0, 100)
				}
			}
			break
		}
	}
	// ビルダーズパーツ（色枠ごとに独立して編集。ラベルにパーツIDは含めない）
	for _, bp := range bpBlocks(raw) {
		curTab = bp.tab
		for k, off := range bp.slotOffs {
			prefix := fmt.Sprintf(tr("色分け%d"), k+1)
			addPaintSlot(prefix, off, []int{0})
			end := off + bp.stride
			if end > len(raw) {
				end = len(raw)
			}
			seg := raw[off:end]
			if ci := bytes.Index(seg, []byte("_col")); ci > 0 {
				addPattern(prefix, off+ci, seg[ci:], []int{0})
			}
		}
	}
	curTab = ""
	// デカール／コーションマーク（色・濃度のみ編集可能。その他は未確認）
	decalCounts := map[string]int{}
	for _, d := range decalSlots(raw) {
		off := d.slotOffs[0]
		key := d.part + d.kind
		decalCounts[key]++
		prefix := ""
		if d.part != "" {
			prefix = d.part + " "
		}
		name := fmt.Sprintf("%s%s%d %s", prefix, d.kind, decalCounts[key], d.tex)
		curTab = d.tab
		add(name+tr(" 色"), "color", "decalcolor",
			append([]int{}, d.slotOffs...),
			fmt.Sprintf("#%02X%02X%02X", raw[off+2], raw[off+1], raw[off]), 0, 0)
		add(name+tr(" 濃度"), "number", "decaldensity",
			[]int{off + 3}, numVal(float64(raw[off+3])/255*100), 0, 100)
	}
	curTab = ""
	// 末尾フラグ（バックパック/盾のみ編集可。FORM/MOVEは条件付きのため表示のみ）
	if f, off, ok := tailFlags(raw); ok {
		bpVal := "0"
		if f[0] == 1 {
			bpVal = "1"
		}
		fields = append(fields, EditField{ID: fmt.Sprintf("f%d", len(fields)), Label: tr("バックパックVISIBILITY"), Type: "select", kind: "byte",
			offsets: []int{off}, Value: bpVal, Options: []EditOption{{"0", "ON"}, {"1", "OFF"}}})
		shVal := "0"
		if f[1] == 2 {
			shVal = "2"
		}
		fields = append(fields, EditField{ID: fmt.Sprintf("f%d", len(fields)), Label: tr("盾ATTACH"), Type: "select", kind: "byte",
			offsets: []int{off + 1}, Value: shVal, Options: []EditOption{{"0", "ON"}, {"2", "OFF"}}})
	}
	return fields
}

func applyEdit(raw []byte, field EditField, value string) error {
	switch field.kind {
	case "color":
		var r, g, b int
		if _, err := fmt.Sscanf(value, "#%02x%02x%02x", &r, &g, &b); err != nil {
			return fmt.Errorf(tr("色の形式が不正です: %s"), value)
		}
		for _, o := range field.offsets {
			raw[o], raw[o+1], raw[o+2] = byte(r), byte(g), byte(b)
		}
	case "decalcolor":
		var r, g, b int
		if _, err := fmt.Sscanf(value, "#%02x%02x%02x", &r, &g, &b); err != nil {
			return fmt.Errorf(tr("色の形式が不正です: %s"), value)
		}
		for _, o := range field.offsets {
			raw[o], raw[o+1], raw[o+2] = byte(b), byte(g), byte(r) // BGR順
		}
	case "decaldensity":
		var v float64
		if _, err := fmt.Sscan(value, &v); err != nil {
			return err
		}
		if v < 0 {
			v = 0
		}
		if v > 100 {
			v = 100
		}
		for _, o := range field.offsets {
			raw[o] = byte(v/100*255 + 0.5)
		}
	case "chipping":
		if err := applyChipping(raw, field.offsets[0], value); err != nil {
			return err
		}
	case "byte":
		var v float64
		if _, err := fmt.Sscan(value, &v); err != nil {
			return err
		}
		for _, o := range field.offsets {
			raw[o] = byte(v)
		}
	case "float100", "emissive", "tiling":
		var v float64
		if _, err := fmt.Sscan(value, &v); err != nil {
			return err
		}
		if v < field.Min {
			v = field.Min
		}
		if v > field.Max {
			v = field.Max
		}
		var internal float64
		switch field.kind {
		case "float100":
			internal = v / 100
		case "emissive":
			internal = interpForward(emissivePoints, v)
		case "tiling":
			internal = tilingInternal(v)
		}
		for _, o := range field.offsets {
			putF32(raw, o, internal)
		}
	default:
		return fmt.Errorf(tr("編集できない項目です"))
	}
	return nil
}

// 設計図名の書き換え（レコード再構築）
func renameRecord(raw []byte, newName string) ([]byte, error) {
	if strings.TrimSpace(newName) == "" {
		return nil, fmt.Errorf(tr("名前が空です"))
	}
	_, nameBytes, ok := fstringName(raw, 4)
	if !ok {
		return nil, fmt.Errorf(tr("設計図データが壊れています"))
	}
	rest := raw[8+nameBytes:]
	var out bytes.Buffer
	out.Write(raw[:4])
	// 非ASCII名はUTF-16LE（負長）で書く（writeFString参照）。
	// 元がASCII名でも、新しい名前に日本語等が含まれればUTF-16になる。
	writeFString(&out, newName)
	out.Write(rest)
	if _, ok := parseHeader(out.Bytes(), 0, -1); !ok {
		return nil, fmt.Errorf(tr("名前変更後の検証に失敗しました"))
	}
	return out.Bytes(), nil
}

func (l Library) duplicate(file string) (newFile, newName string, err error) {
	raw, err := os.ReadFile(filepath.Join(l.Folder, filepath.Base(file)))
	if err != nil {
		return "", "", err
	}
	name, _, ok := fstringName(raw, 4)
	if !ok {
		return "", "", fmt.Errorf(tr("設計図データが壊れています"))
	}
	// 既存の名前とファイル名を避ける
	existingNames := map[string]bool{}
	if entries, e := l.entries(false); e == nil {
		for _, en := range entries {
			existingNames[en.Name] = true
		}
	}
	candidate := name + tr(" のコピー")
	for i := 2; existingNames[candidate]; i++ {
		candidate = fmt.Sprintf(tr("%s のコピー%d"), name, i)
	}
	newRaw, err := renameRecord(raw, candidate)
	if err != nil {
		return "", "", err
	}
	newFile = normalizedHash(newRaw) + ".gb4bp"
	if _, err := os.Stat(filepath.Join(l.Folder, newFile)); err == nil {
		newFile = fmt.Sprintf("%s_%s.gb4bp", normalizedHash(newRaw), time.Now().Format("20060102_150405"))
	}
	if err := os.WriteFile(filepath.Join(l.Folder, newFile), newRaw, 0o644); err != nil {
		return "", "", err
	}
	clearDeletedLibraryFile(l.Folder, newFile)
	copyOriginSidecar(filepath.Join(l.Folder, filepath.Base(file)),
		filepath.Join(l.Folder, newFile))
	// 再パース検証
	check, err := os.ReadFile(filepath.Join(l.Folder, newFile))
	if err != nil {
		return "", "", err
	}
	if n, _, ok := fstringName(check, 4); !ok || n != candidate {
		return "", "", fmt.Errorf(tr("複製後の検証に失敗しました"))
	}
	return newFile, candidate, nil
}

func (l Library) edit(file, newName string, edits map[string]string) error {
	path := filepath.Join(l.Folder, filepath.Base(file))
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	fields := collectEditFields(raw)
	byID := map[string]EditField{}
	for _, f := range fields {
		byID[f.ID] = f
	}
	out := append([]byte{}, raw...)
	for id, value := range edits {
		f, ok := byID[id]
		if !ok {
			return fmt.Errorf(tr("不明な編集項目です: %s"), id)
		}
		if value == f.Value {
			continue
		}
		if err := applyEdit(out, f, value); err != nil {
			return fmt.Errorf("%s: %w", f.Label, err)
		}
	}
	if newName != "" {
		// 名前が同じでも書き直し、旧形式（UTF-8の正の長さ）の
		// 日本語名をゲーム形式（UTF-16負長）に正規化する
		out, err = renameRecord(out, newName)
		if err != nil {
			return err
		}
	}
	// 再パース検証
	if _, ok := parseHeader(out, 0, -1); !ok {
		return fmt.Errorf(tr("編集後の検証に失敗しました（保存していません）"))
	}
	extractDetail(out)
	// バックアップしてから保存
	backup := path + ".bak_" + time.Now().Format("20060102_150405")
	if err := os.WriteFile(backup, raw, 0o644); err != nil {
		return err
	}
	return os.WriteFile(path, out, 0o644)
}
