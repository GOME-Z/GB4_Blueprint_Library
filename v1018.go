package main

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
)

// ---- チッピング質感（v1.0.18） ----
// 2026-12-22 に現在の機体（ボディ）で全種類サンプル取得。
// ウェザリングブロック: [色3][濃度][粒状感f][チッピング強度f]
// [質感コード4][付随float +16][?][?][付随float +28][2.0f相当]...
// 質感を変えるとコード4バイトと +16 / +28 のfloatが一緒に変わるため、
// 編集時は3点セットで書き換える。
type chippingTexture struct {
	code string // 4バイトの16進（大文字）
	name string
	f16  float64
	f28  float64
}

var chippingTextures = []chippingTexture{
	{"AAAAAA0E", tr("デフォルト"), 0.1, 10.0},
	{"FAD2C808", tr("赤錆"), 0.5, 8.0},
	{"C8D2D70A", tr("黒錆"), 0.3, 4.0},
	{"C3F0D702", tr("緑錆"), 0.2, 6.0},
	{"FFFFFF1E", tr("ライトメタル"), 0.1, 2.0},
	{"D0C8C31E", tr("ダークメタル"), 0.1, 1.2},
	{"FFD7461E", tr("ゴールド"), 0.05, 0.5},
	{"FFB28D1E", tr("コッパー"), 0.2, 1.0},
	{"FFF08C1E", tr("ブラス"), 0.2, 0.5},
	{"F5F1DD28", tr("クロームシルバー"), 0.02, 0.4},
	{"ADB8C708", tr("チャコール"), 0.75, 3.8},
	{"FFFFFF03", tr("錆"), 0.1, 6.0},
}

func chippingCodeHex(code []byte) string {
	return strings.ToUpper(hex.EncodeToString(code))
}

func chippingName(code []byte) string {
	h := chippingCodeHex(code)
	for _, t := range chippingTextures {
		if t.code == h {
			return t.name
		}
	}
	return tr("コード ") + h
}

// ウェザリングブロック先頭 off に対する質感選択フィールド
func chippingEditField(idNum int, label string, raw []byte, off int) EditField {
	cur := chippingCodeHex(raw[off+12 : off+16])
	var opts []EditOption
	found := false
	for _, t := range chippingTextures {
		opts = append(opts, EditOption{t.code, t.name})
		if t.code == cur {
			found = true
		}
	}
	if !found {
		opts = append([]EditOption{{cur, tr("コード ") + cur + tr("（未知）")}}, opts...)
	}
	return EditField{ID: fmt.Sprintf("f%d", idNum), Label: label, Type: "select", kind: "chipping",
		offsets: []int{off}, Value: cur, Options: opts}
}

func applyChipping(raw []byte, off int, value string) error {
	value = strings.ToUpper(strings.TrimSpace(value))
	for _, t := range chippingTextures {
		if t.code == value {
			code, err := hex.DecodeString(t.code)
			if err != nil {
				return err
			}
			copy(raw[off+12:off+16], code)
			putF32(raw, off+16, t.f16)
			putF32(raw, off+28, t.f28)
			return nil
		}
	}
	// 未知コードはそのまま4バイトだけ書く（付随floatは触らない）
	code, err := hex.DecodeString(value)
	if err != nil || len(code) != 4 {
		return fmt.Errorf(tr("チッピング質感コードが不正です: %s"), value)
	}
	copy(raw[off+12:off+16], code)
	return nil
}

// ---- 設計図シェア文字列（v1.0.18） ----
// 形式: GB4BP1: + base64(zlib([名前長2バイトLE][名前UTF-8][ガンプラ本体]))
// サムネイル・スロット番号・日時は含めない。取り込み時は空のサムネイル
// （300x70 の透明画像）を付けて設計図レコードに組み立てる。
// 未所有パーツを含む設計図や、サムネイルなし（空）の設計図を
// ゲーム内で開いた場合の挙動は未確認。ジオラマは対象外。

const sharePrefix = "GB4BP1:"

func shareCodeFromRecord(raw []byte) (string, error) {
	name, nameBytes, ok := fstringName(raw, 4)
	if !ok {
		return "", fmt.Errorf(tr("設計図データが壊れています"))
	}
	thumbOff := 8 + nameBytes + 16
	if thumbOff > len(raw) {
		return "", fmt.Errorf(tr("設計図データが壊れています"))
	}
	thumbSize := i32(raw, thumbOff-4)
	bodyOff := thumbOff + thumbSize
	if thumbSize <= 0 || bodyOff >= len(raw) {
		return "", fmt.Errorf(tr("設計図データが壊れています"))
	}
	body := raw[bodyOff:]
	var payload bytes.Buffer
	binary.Write(&payload, binary.LittleEndian, uint16(len(name)))
	payload.WriteString(name)
	payload.Write(body)
	var comp bytes.Buffer
	zw, err := zlib.NewWriterLevel(&comp, zlib.BestCompression)
	if err != nil {
		return "", err
	}
	if _, err := zw.Write(payload.Bytes()); err != nil {
		return "", err
	}
	if err := zw.Close(); err != nil {
		return "", err
	}
	return sharePrefix + base64.StdEncoding.EncodeToString(comp.Bytes()), nil
}

func blankThumbnail() ([]byte, error) {
	// ゲーム保存サムネイルのzstdフレームはチェックサム無し
	// （ヘッダー a0）。既定のチェックサム付き（a4）で書いた
	// シェア取り込み設計図を書き戻すと、ゲームがセーブを
	// 認識できなくなる報告（2027-01-02）があるため、真正形式に合わせる。
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderCRC(false))
	if err != nil {
		return nil, err
	}
	defer enc.Close()
	return enc.EncodeAll(make([]byte, thumbW*thumbH*4), nil), nil
}

// シェア文字列から設計図レコードを組み立てる（nameOverride があれば優先）
func recordFromShareCode(code, nameOverride string) ([]byte, string, error) {
	code = strings.TrimSpace(code)
	if !strings.HasPrefix(code, sharePrefix) {
		return nil, "", fmt.Errorf(tr("シェア文字列の形式が違います（%s で始まる文字列を貼り付けてください）"), sharePrefix)
	}
	comp, err := base64.StdEncoding.DecodeString(strings.TrimSpace(code[len(sharePrefix):]))
	if err != nil {
		return nil, "", fmt.Errorf(tr("シェア文字列が壊れています（base64デコード失敗）"))
	}
	zr, err := zlib.NewReader(bytes.NewReader(comp))
	if err != nil {
		return nil, "", fmt.Errorf(tr("シェア文字列が壊れています（展開失敗）"))
	}
	payload, err := io.ReadAll(io.LimitReader(zr, 4<<20))
	zr.Close()
	if err != nil || len(payload) < 3 {
		return nil, "", fmt.Errorf(tr("シェア文字列が壊れています（展開失敗）"))
	}
	nameLen := int(binary.LittleEndian.Uint16(payload))
	if 2+nameLen >= len(payload) {
		return nil, "", fmt.Errorf(tr("シェア文字列が壊れています（名前が読めません）"))
	}
	name := string(payload[2 : 2+nameLen])
	body := payload[2+nameLen:]
	if strings.TrimSpace(nameOverride) != "" {
		name = strings.TrimSpace(nameOverride)
	}
	if name == "" {
		name = tr("シェア設計図")
	}
	// 本体の検証: メインパーツ6件が読めること
	blocks := partBlocks(body)
	mains := 0
	for _, b := range blocks {
		if b.mainIdx >= 0 {
			mains++
		}
	}
	if mains < 6 {
		return nil, "", fmt.Errorf(tr("設計図データとして読み取れませんでした（パーツ情報が不足しています）"))
	}
	thumb, err := blankThumbnail()
	if err != nil {
		return nil, "", err
	}
	var out bytes.Buffer
	binary.Write(&out, binary.LittleEndian, int32(7))
	writeFString(&out, name)
	binary.Write(&out, binary.LittleEndian, int32(0))
	ticks := time.Now().Unix()*10000000 + 621355968000000000
	binary.Write(&out, binary.LittleEndian, ticks)
	binary.Write(&out, binary.LittleEndian, int32(len(thumb)))
	out.Write(thumb)
	out.Write(body)
	raw := out.Bytes()
	if _, ok := parseHeader(raw, 0, -1); !ok {
		return nil, "", fmt.Errorf(tr("取り込み後の検証に失敗しました"))
	}
	extractDetail(raw)
	extraDetail(raw)
	collectEditFields(raw)
	return raw, name, nil
}

// ライブラリ設計図のシェア文字列を出力する
func (l Library) shareExport(file string) (code, name string, err error) {
	raw, err := os.ReadFile(filepath.Join(l.Folder, filepath.Base(file)))
	if err != nil {
		return "", "", err
	}
	name, _, ok := fstringName(raw, 4)
	if !ok {
		return "", "", fmt.Errorf(tr("設計図データが壊れています"))
	}
	code, err = shareCodeFromRecord(raw)
	return code, name, err
}

// 現在の機体のシェア文字列を出力する（セーブは変更しない）
func shareExportCurrent(savePath string) (code, name string, err error) {
	data, err := os.ReadFile(savePath)
	if err != nil {
		return "", "", err
	}
	raw, machineName, ok := currentMachineRecord(data, "")
	if !ok {
		return "", "", fmt.Errorf(tr("現在の機体データが読み取れませんでした"))
	}
	code, err = shareCodeFromRecord(raw)
	return code, machineName, err
}

// セーブ内設計図（index）のシェア文字列を出力する
func shareExportSave(savePath string, index int) (code, name string, err error) {
	data, err := os.ReadFile(savePath)
	if err != nil {
		return "", "", err
	}
	sec, err := locateSection(data)
	if err != nil || index < 0 || index >= len(sec.Records) {
		return "", "", fmt.Errorf(tr("設計図が見つかりませんでした"))
	}
	rec := sec.Records[index]
	code, err = shareCodeFromRecord(data[rec.Start:rec.End])
	return code, rec.Name, err
}

// シェア文字列をライブラリに取り込む
func (l Library) shareImport(code, nameOverride string) (string, error) {
	raw, name, err := recordFromShareCode(code, nameOverride)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(l.Folder, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(l.Folder, normalizedHash(raw)+".gb4bp")
	if _, err := os.Stat(path); err == nil {
		return name, nil // 同じ内容が既にライブラリにある
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return "", err
	}
	clearDeletedLibraryFile(l.Folder, filepath.Base(path))
	check, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if n, _, ok := fstringName(check, 4); !ok || n != name {
		return "", fmt.Errorf(tr("保存後の検証に失敗しました"))
	}
	return name, nil
}
