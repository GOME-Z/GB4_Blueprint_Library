package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
)

// ---- 現在の機体由来レコードの破損防止（v1.0.36） ----
//
// 現在の機体本体は設計図ボディとほぼ同形式だが、モーション直前だけ違う。
// 正規設計図:
//   ... [フラグ4バイト][02 00 00 00][motion名FString]
//       [01 00 00 00][値4バイト][00 00 ff ff][1バイト][20]
// 現在の機体:
//   ... [スキル名FString s_...][フラグ4バイト][02 00 00 00][motion名FString] ...
// スキル名FStringを残したまま書き戻すと、ゲームがフラグ位置から
// 読み始めるため以降がずれ、セーブ全体が読めなくなる（実機報告）。
// 合成時はフラグ直前で終わる s_ FString だけを構造的に特定して除去し、
// 特定できない／モーションが無い場合は書き戻しを禁止する（推測で書かない）。
//
// 実サンプル群（正規設計図455件）で確認した尾部の形は2つ:
//   (1) motion_... 形（360件）: 上記。末尾 [00 00 ff ff] の次の1バイトは
//       00/04 以外（01/03/08/0c）も実在するため値は問わない。
//   (2) None 形（95件、モーション未設定の正規設計図）:
//       [フラグ4][02 00 00 00][05 00 00 00]None\0[00×13][20]
// どちらでもない尾部、フラグ直前の s_ FString、現在の機体側マーカー
// （PL_INIT FString／Noneトレーラー）を含む本体は書き戻しを止める。
// 自動修復はしない（除去後の実機受理が未確認のため、旧ファイルは
// ゲーム内で設計図として保存し直してもらう）。
//
// デカール／コーションマーク（本体内の投影zstd）を含む現在の機体は、
// s_ 除去後も書き戻しを禁止する。失敗事例そのものがデカール付きで、
// その機体のデカール配列が設計図形式と等価か証明できていないため。
// デカール無しの場合は、実サンプル多数で s_ 除去後の本体がゲーム保存
// 設計図の本体とバイト一致することを確認済みのため許可する。
// 正規のデカール付き設計図（ゲーム保存・取り込み）は従来通り許可する
// （特徴だけでは合成品と区別できないため、出自サイドカーで管理する）。

// skillFStringBefore は flagStart の直前で終わる s_ で始まるFString
// （[長さ4][s_... \0]）の候補を構造的に探す。単なる文字列検索ではなく、
// 長さフィールドが終端と一致し、内容が識別子文字だけであることを要求する。
// 候補が複数あれば曖昧として ambiguous=true を返す。
func skillFStringBefore(raw []byte, flagStart int) (start int, found, ambiguous bool) {
	if flagStart <= 0 || flagStart > len(raw) || raw[flagStart-1] != 0 {
		return 0, false, false
	}
	for s := flagStart - 3; s >= 4 && s >= flagStart-132; s-- {
		if raw[s] != 's' || raw[s+1] != '_' {
			continue
		}
		if i32(raw, s-4) != flagStart-s {
			continue
		}
		ok := true
		for _, c := range raw[s : flagStart-1] {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' ||
				c >= '0' && c <= '9' || c == '_') {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		if found {
			return start, true, true
		}
		start, found = s, true
	}
	return start, found, false
}

// blueprintTailFlagStart は本体（末尾 0x20 を含む設計図ボディ）の尾部が
// 正規形なら、フラグ4バイトの開始位置を返す。正規形でなければ -1。
func blueprintTailFlagStart(body []byte) int {
	n := len(body)
	if n < 32 || body[n-1] != 0x20 {
		return -1
	}
	// (2) None 形: [flag4][02 00 00 00][05 00 00 00]None\0[00×13][20]
	noneSuffix := []byte{2, 0, 0, 0, 5, 0, 0, 0, 'N', 'o', 'n', 'e', 0}
	if n >= len(noneSuffix)+4+14 {
		base := n - 14 - len(noneSuffix) // フラグ直後
		if bytes.Equal(body[base:base+len(noneSuffix)], noneSuffix) &&
			bytes.Equal(body[n-14:n-1], make([]byte, 13)) {
			return base - 4
		}
	}
	// (1) motion 形:
	// [flag4][02 00 00 00][長さ][motion_...\0][01 00 00 00][値][00 00 ff ff][x][20]
	if !bytes.Equal(body[n-6:n-2], []byte{0, 0, 0xff, 0xff}) ||
		!bytes.Equal(body[n-14:n-10], []byte{1, 0, 0, 0}) ||
		body[n-15] != 0 {
		return -1
	}
	motionEnd := n - 15 // motion名の終端（\0 の位置）
	for s := motionEnd - 8; s >= 12 && s >= motionEnd-64; s-- {
		if !bytes.HasPrefix(body[s:], []byte("motion_")) {
			continue
		}
		if i32(body, s-4) != motionEnd-s+1 {
			continue
		}
		if !bytes.Equal(body[s-8:s-4], []byte{2, 0, 0, 0}) {
			continue
		}
		ok := true
		for _, c := range body[s:motionEnd] {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' ||
				c >= '0' && c <= '9' || c == '_') {
				ok = false
				break
			}
		}
		if ok {
			return s - 12
		}
	}
	return -1
}

var (
	plInitFString  = []byte{8, 0, 0, 0, 'P', 'L', '_', 'I', 'N', 'I', 'T', 0}
	currentTrailer = []byte{5, 0, 0, 0, 'N', 'o', 'n', 'e', 0, 0x20, 1, 0, 0, 0}
)

// validateBlueprintBody は設計図ボディ（サムネイル以降、末尾 0x20 含む）が
// 書き戻してよい形か検証する。不正なら理由（翻訳済み）を返す。
func validateBlueprintBody(body []byte) error {
	if bytes.Contains(body, plInitFString) || bytes.Contains(body, currentTrailer) {
		return fmt.Errorf(tr("現在の機体側のデータ（PL_INIT／トレーラー）が含まれています"))
	}
	flagStart := blueprintTailFlagStart(body)
	if flagStart < 0 {
		return fmt.Errorf(tr("本体の末尾が設計図の形式になっていません"))
	}
	if _, found, _ := skillFStringBefore(body, flagStart); found {
		return fmt.Errorf(tr("モーション直前にスキル名が残っています"))
	}
	return nil
}

// recordBody はレコードからボディ（サムネイル以降）を取り出す。
func recordBody(raw []byte) ([]byte, string, bool) {
	if _, ok := parseHeader(raw, 0, -1); !ok {
		return nil, "", false
	}
	name, nameBytes, ok := fstringName(raw, 4)
	if !ok {
		return nil, "", false
	}
	thumbOff := 8 + nameBytes + 16
	thumbSize := i32(raw, thumbOff-4)
	if thumbSize <= 0 || thumbOff+thumbSize >= len(raw) {
		return nil, "", false
	}
	return raw[thumbOff+thumbSize:], name, true
}

// validateBlueprintRecordForWriteBack はライブラリ設計図1件を書き戻し前に
// 検証する（ヘッダー・サムネイル展開・本体内）。不正なら利用者向け
// エラーを返す。自動修復はしない。
func validateBlueprintRecordForWriteBack(raw []byte) error {
	body, name, ok := recordBody(raw)
	if !ok {
		name, _, _ = fstringName(raw, 4)
		return writeBackBlockedError(name,
			fmt.Errorf(tr("ヘッダーまたはサムネイルが壊れています")))
	}
	// サムネイルが 300x70 BGRA に展開できること
	_, nameBytes, _ := fstringName(raw, 4)
	thumbOff := 8 + nameBytes + 16
	thumbSize := i32(raw, thumbOff-4)
	thumb, err := zstdDecoder.DecodeAll(raw[thumbOff:thumbOff+thumbSize], nil)
	if err != nil || len(thumb) != thumbW*thumbH*4 {
		return writeBackBlockedError(name,
			fmt.Errorf(tr("ヘッダーまたはサムネイルが壊れています")))
	}
	if !bytes.HasPrefix(body, blueprintBodyHeader) {
		return writeBackBlockedError(name,
			fmt.Errorf(tr("本体の先頭が設計図の形式になっていません")))
	}
	if err := validateBlueprintBody(body); err != nil {
		return writeBackBlockedError(name, err)
	}
	return nil
}

func writeBackBlockedError(name string, reason error) error {
	if name == "" {
		name = tr("設計図")
	}
	return fmt.Errorf(tr("「%s」は書き戻せません（%s）。現在の機体由来の旧ファイルの可能性があります。ゲーム内で設計図として保存し直してから取り込んでください。"), name, reason)
}

// normalizeCurrentMachineBody は現在の機体本体（末尾 0x20 なし）を
// 設計図ボディ形に直す。モーション尾部が正規形で、フラグ直前の
// s_ FString が一意に特定できれば除去して writable=true。
// スキル名が無い場合も尾部が正規形なら writable=true。
// それ以外（モーション無し・曖昧・尾部不正）は本体を変えず
// writable=false（ライブラリ保存は可、書き戻しは検証で止まる）。
// bodyHasDecalData は本体にデカール／コーションマークの投影データ
// （パスまたはzstdフレーム）があるか。実サンプルでは両者は一致する。
func bodyHasDecalData(body []byte) bool {
	return bytes.Contains(body, []byte("/Game/Model/Decal/")) ||
		bytes.Contains(body, []byte("/Game/Model/CautionMark/")) ||
		bytes.Contains(body, zstdMagic)
}

func normalizeCurrentMachineBody(body []byte) (out []byte, writable bool) {
	if bodyHasDecalData(body) {
		// 等価証明が無いため s_ も除去せず、そのまま書き戻し不可にする
		// （s_ が残ることで旧ファイル検査でも止まる）。
		return body, false
	}
	withTail := append(append([]byte{}, body...), 0x20)
	flagStart := blueprintTailFlagStart(withTail)
	if flagStart < 0 {
		return body, false
	}
	start, found, ambiguous := skillFStringBefore(withTail, flagStart)
	if ambiguous {
		return body, false
	}
	if !found {
		if err := validateBlueprintBody(withTail); err != nil {
			return body, false
		}
		return body, true
	}
	// [長さ4][s_...\0] を除去する
	removed := append(append([]byte{}, body[:start-4]...), body[flagStart:]...)
	check := append(append([]byte{}, removed...), 0x20)
	if err := validateBlueprintBody(check); err != nil {
		return body, false
	}
	return removed, true
}

// currentMachineWarning は書き戻し不可の現在の機体に対する警告文。
func currentMachineWarning() string {
	return tr("この機体はデカール付き／モーション未設定等のため、ライブラリに保存してもセーブへ書き戻せません。ゲーム内で設計図として保存してから取り込んでください。")
}

// ---- 出自サイドカー（v1.0.36） ----
// 現在の機体から合成したライブラリファイルの出自を
// <ファイル名>.origin.json に記録する。.gb4bp 自体の形式は変えないため
// 旧バージョン互換は壊れない（旧版はサイドカーを無視する）。
// writable=false の合成品は、本体検査を通っても書き戻しを止める。

type libraryOrigin struct {
	Origin   string `json:"origin"`
	Writable bool   `json:"writable"`
	Version  string `json:"version"`
}

func originSidecarPath(libraryFilePath string) string {
	return libraryFilePath + ".origin.json"
}

func writeOriginSidecar(libraryFilePath string, writable bool) error {
	data, err := json.Marshal(libraryOrigin{
		Origin: "current-machine", Writable: writable, Version: appVersion})
	if err != nil {
		return err
	}
	return os.WriteFile(originSidecarPath(libraryFilePath), data, 0o644)
}

// originBlocksWriteBack はサイドカーが出自＝現在の機体で
// 書き戻し不可と記録している場合に true。
func originBlocksWriteBack(libraryFilePath string) bool {
	data, err := os.ReadFile(originSidecarPath(libraryFilePath))
	if err != nil {
		return false
	}
	var o libraryOrigin
	if err := json.Unmarshal(data, &o); err != nil {
		return false
	}
	return o.Origin == "current-machine" && !o.Writable
}

func copyOriginSidecar(srcFile, dstFile string) {
	if data, err := os.ReadFile(originSidecarPath(srcFile)); err == nil {
		os.WriteFile(originSidecarPath(dstFile), data, 0o644)
	}
}

func removeOriginSidecar(libraryFilePath string) {
	os.Remove(originSidecarPath(libraryFilePath))
}
