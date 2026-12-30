package main

// v1.0.36: 現在の機体由来レコードがセーブを壊す問題の回帰テスト。
// 実サンプルがある環境（GB4_TEST_SAVES_DIR または ../../user/files）
// でのみ実物テストが走り、無ければ合成データのテストだけ走る。

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testSavesDir(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("GB4_TEST_SAVES_DIR")
	if dir == "" {
		dir = filepath.Join("..", "..", "user", "files")
	}
	if _, err := os.Stat(filepath.Join(dir,
		"GUNDAMBREAKER4_cannot_read_cur_to_lib_without_save_as_blueprint.sav")); err != nil {
		t.Skip("実サンプルセーブが無いためスキップ")
	}
	return dir
}

func readSave(t *testing.T, dir, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func sectionRecords(t *testing.T, data []byte) []Record {
	t.Helper()
	sec, diag, err := locateSectionDiag(data)
	if err != nil {
		t.Fatalf("セクション検出失敗: %v (%s)", err, diag)
	}
	return sec.Records
}

// 合成: フラグ直前の s_ FString だけ除去され、別位置の s_ は残る。
// 曖昧な場合は除去せず writable=false。
func TestNormalizeCurrentMachineBodySynthetic(t *testing.T) {
	mk := func(prefix []byte, skill string) []byte {
		var b bytes.Buffer
		b.Write(prefix)
		if skill != "" {
			binary.Write(&b, binary.LittleEndian, int32(len(skill)+1))
			b.WriteString(skill)
			b.WriteByte(0)
		}
		b.Write([]byte{1, 2, 5, 0}) // フラグ
		binary.Write(&b, binary.LittleEndian, int32(2))
		binary.Write(&b, binary.LittleEndian, int32(len("motion_001_Montage")+1))
		b.WriteString("motion_001_Montage")
		b.WriteByte(0)
		binary.Write(&b, binary.LittleEndian, int32(1))
		binary.Write(&b, binary.LittleEndian, int32(0x37))
		b.Write([]byte{0, 0, 0xff, 0xff, 0})
		return b.Bytes()
	}
	// 別位置の s_ FString は残り、フラグ直前だけ消える
	prefix := append([]byte{9, 0, 0, 0}, []byte("s_keep_me\x00")...)
	body := mk(prefix, "s_saber_saber")
	out, writable := normalizeCurrentMachineBody(body)
	if !writable {
		t.Fatal("正規化できるはずが writable=false")
	}
	if !bytes.Contains(out, []byte("s_keep_me")) {
		t.Fatal("別位置の s_ まで消えている")
	}
	if bytes.Contains(out, []byte("s_saber_saber")) {
		t.Fatal("フラグ直前の s_ が残っている")
	}
	if err := validateBlueprintBody(append(append([]byte{}, out...), 0x20)); err != nil {
		t.Fatalf("正規化後が検証を通らない: %v", err)
	}
	// スキル名なし: そのまま writable
	if _, writable := normalizeCurrentMachineBody(mk(nil, "")); !writable {
		t.Fatal("スキル名なしの正規尾部が writable=false")
	}
	// モーション無し: writable=false、本体不変
	noMotion := []byte{1, 2, 3, 4, 5}
	out, writable = normalizeCurrentMachineBody(noMotion)
	if writable || !bytes.Equal(out, noMotion) {
		t.Fatal("モーション無しが writable になっている")
	}
	// 曖昧: s_a_s_b の内側 s_b も長さ一致候補になる形
	// [長さ][s_x...] の中に [長さ相当バイト]s_... が重なる場合
	amb := mk(nil, "s_aaaaaaaaa")
	// 内側候補を作る: 文字列中の位置に長さフィールド相当を埋めるのは
	// 識別子文字制約で難しいため、直接 skillFStringBefore で確認する
	_ = amb
	raw := []byte{14, 0, 0, 0}
	raw = append(raw, []byte("s_saber_saber\x00")...)
	raw = append(raw, 0, 0, 0, 0) // フラグ
	if _, found, ambiguous := skillFStringBefore(raw, len(raw)-4); !found || ambiguous {
		t.Fatalf("一意候補の判定が違う found=%v ambiguous=%v", found, ambiguous)
	}
}

// 実物: デカール付き現在の機体（報告事例）は合成しても書き戻し不可で、
// cannot の追加レコードも検証で弾かれること。差は s_ FString 分だけだが、
// デカール配列の等価証明が無いため安全側で止める。
func TestCurrentMachineSynthesisReal(t *testing.T) {
	dir := testSavesDir(t)
	before := readSave(t, dir, "GUNDAMBREAKER4-7ae26a02.sav")
	cannot := readSave(t, dir,
		"GUNDAMBREAKER4_cannot_read_cur_to_lib_without_save_as_blueprint.sav")

	raw, _, writable, ok := currentMachineRecordEx(before, "")
	if !ok {
		t.Fatal("現在の機体合成失敗")
	}
	if writable {
		t.Fatal("デカール付き現在の機体が writable になっている")
	}
	if err := validateBlueprintRecordForWriteBack(raw); err == nil {
		t.Fatal("デカール付き合成レコードが書き戻し検証を通ってしまった")
	}
	recs := sectionRecords(t, cannot)
	if len(recs) != 6 {
		t.Fatalf("cannot は6件のはず: %d", len(recs))
	}
	bad := cannot[recs[5].Start:recs[5].End]
	if err := validateBlueprintRecordForWriteBack(bad); err == nil {
		t.Fatal("cannot 追加レコード（旧不良ファイル相当）が検証を通ってしまった")
	} else if !strings.Contains(err.Error(), "書き戻せません") {
		t.Fatalf("エラーメッセージが想定と違う: %v", err)
	}
	// 合成本体は cannot 追加レコード本体と同一（s_ を除去していない）
	badBody, _, _ := recordBody(bad)
	rawBody, _, _ := recordBody(raw)
	if !bytes.Equal(badBody, rawBody) {
		t.Fatal("合成本体が cannot 追加レコード本体と一致しない")
	}
	if !bodyHasDecalData(rawBody) {
		t.Fatal("デカール検出ができていない")
	}
}

// 実物: デカール無し現在の機体は s_ 除去後にゲーム保存設計図の本体と
// バイト一致し、書き戻しもできること。正規のデカール付き設計図は
// 従来通り書き戻せること。
func TestDecalLessCurrentMachineWritable(t *testing.T) {
	dir := testSavesDir(t)
	data := readSave(t, dir, "GUNDAMBREAKER4-011a06c3.sav")
	raw, _, writable, ok := currentMachineRecordEx(data, "")
	if !ok || !writable {
		t.Fatalf("デカール無し現在の機体が writable でない ok=%v writable=%v", ok, writable)
	}
	if err := validateBlueprintRecordForWriteBack(raw); err != nil {
		t.Fatalf("合成レコードが検証を通らない: %v", err)
	}
	rawBody, _, _ := recordBody(raw)
	found := false
	for _, r := range sectionRecords(t, data) {
		body, _, _ := recordBody(data[r.Start:r.End])
		if bytes.Equal(body, rawBody) {
			found = true
		}
	}
	if !found {
		t.Fatal("s_ 除去後の本体が正規設計図本体とバイト一致しない")
	}
	// ライブラリ保存（出自サイドカー付き）→ 書き戻し成功
	libDir := t.TempDir()
	lib := Library{Folder: libDir}
	saveCopy := filepath.Join(t.TempDir(), "GUNDAMBREAKER4.sav")
	if err := os.WriteFile(saveCopy, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, warning, err := lib.saveCurrentMachine(saveCopy, ""); err != nil || warning != "" {
		t.Fatalf("ライブラリ保存失敗 warning=%q err=%v", warning, err)
	}
	entries, err := lib.entries(false)
	if err != nil || len(entries) != 1 || entries[0].Warning != "" {
		t.Fatalf("entries が想定と違う %+v err=%v", entries, err)
	}
	if _, err := os.Stat(originSidecarPath(filepath.Join(libDir, entries[0].File))); err != nil {
		t.Fatalf("出自サイドカーが無い: %v", err)
	}
	if _, err := lib.exportToSave(saveCopy, []string{entries[0].File}); err != nil {
		t.Fatalf("デカール無し合成品の書き戻し失敗: %v", err)
	}
	// 正規デカール付き設計図（他人のセーブ由来）は書き戻せる
	other := readSave(t, dir, "GUNDAMBREAKER4-992448ae.sav")
	lib2 := Library{Folder: t.TempDir()}
	otherCopy := filepath.Join(t.TempDir(), "GUNDAMBREAKER4.sav")
	if err := os.WriteFile(otherCopy, other, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := lib2.importFromSave(otherCopy); err != nil {
		t.Fatal(err)
	}
	entries2, err := lib2.entries(false)
	if err != nil {
		t.Fatal(err)
	}
	decalOK := false
	for _, e := range entries2 {
		raw2, err := os.ReadFile(filepath.Join(lib2.Folder, e.File))
		if err != nil {
			t.Fatal(err)
		}
		body, _, _ := recordBody(raw2)
		if bodyHasDecalData(body) && e.Warning == "" {
			decalOK = true
		}
	}
	if !decalOK {
		t.Fatal("正規デカール付き設計図が全て警告になっている")
	}
}

// 出自サイドカーが書き戻し不可なら本体検査を通っても止まり、
// 複製にも引き継がれること。重複名の書き戻しとサムネイル破損検出も確認。
func TestOriginSidecarAndMisc(t *testing.T) {
	dir := testSavesDir(t)
	hsu0 := readSave(t, dir, "GUNDAMBREAKER4_-_Copy__2.sav")
	other := readSave(t, dir, "GUNDAMBREAKER4-992448ae.sav")
	libDir := t.TempDir()
	lib := Library{Folder: libDir}
	saveCopy := filepath.Join(t.TempDir(), "GUNDAMBREAKER4.sav")
	if err := os.WriteFile(saveCopy, hsu0, 0o644); err != nil {
		t.Fatal(err)
	}
	otherCopy := filepath.Join(t.TempDir(), "GUNDAMBREAKER4.sav")
	if err := os.WriteFile(otherCopy, other, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := lib.importFromSave(otherCopy); err != nil {
		t.Fatal(err)
	}
	entries, err := lib.entries(false)
	if err != nil || len(entries) == 0 {
		t.Fatalf("entries 失敗 err=%v", err)
	}
	good := entries[0].File
	// 重複名: 同じファイルを2回書き戻すと同名2件・別スロットになる
	if _, err := lib.exportToSave(saveCopy, []string{good, good}); err != nil {
		t.Fatalf("重複名書き戻し失敗: %v", err)
	}
	out, _ := os.ReadFile(saveCopy)
	recs := sectionRecords(t, out)
	if len(recs) != 2 || recs[0].Name != recs[1].Name || recs[0].Index == recs[1].Index {
		t.Fatalf("重複名の結果が想定と違う: %+v", recs)
	}
	// サイドカーで不可にすると止まる
	if err := writeOriginSidecar(filepath.Join(libDir, good), false); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.exportToSave(saveCopy, []string{good}); err == nil {
		t.Fatal("出自サイドカー不可でも書き戻せてしまった")
	}
	// 複製にも引き継がれる
	newFile, _, err := lib.duplicate(good)
	if err != nil {
		t.Fatal(err)
	}
	if !originBlocksWriteBack(filepath.Join(libDir, newFile)) {
		t.Fatal("複製に出自サイドカーが引き継がれていない")
	}
	// サムネイル破損は検証で弾く
	raw, err := os.ReadFile(filepath.Join(libDir, good))
	if err != nil {
		t.Fatal(err)
	}
	_, nameBytes, _ := fstringName(raw, 4)
	raw[8+nameBytes+16+10] ^= 0xff
	if err := validateBlueprintRecordForWriteBack(raw); err == nil {
		t.Fatal("サムネイル破損が検証を通ってしまった")
	}
}

// 実物: サンプル群の正規設計図が全て書き戻し検証を通り、
// cannot の追加レコードだけが弾かれること（None尾部・末尾バイト
// 00/04以外を含む）。
func TestValidateAllSampleBlueprints(t *testing.T) {
	dir := testSavesDir(t)
	files, err := filepath.Glob(filepath.Join(dir, "*.sav"))
	if err != nil {
		t.Fatal(err)
	}
	pass, blocked := 0, 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		sec, _, err := locateSectionDiag(data)
		if err != nil {
			continue // 設計図セクションの無い旧サンプル
		}
		for _, r := range sec.Records {
			raw := data[r.Start:r.End]
			if err := validateBlueprintRecordForWriteBack(raw); err != nil {
				blocked++
				if !strings.Contains(filepath.Base(f), "cannot_read") {
					t.Errorf("正規設計図が弾かれた: %s スロット%d「%s」: %v",
						filepath.Base(f), r.Index, r.Name, err)
				}
			} else {
				pass++
			}
		}
	}
	t.Logf("検証通過=%d件 遮断=%d件", pass, blocked)
	if pass == 0 || blocked != 1 {
		t.Fatalf("通過=%d 遮断=%d（遮断は cannot 追加レコード1件だけのはず）", pass, blocked)
	}
}

// 実物: 正規設計図の取り込み→削除→書き戻し往復でレコードが
// バイト一致し、設計図0件セーブへの書き戻しもできること。
func TestRoundTripAndZeroBlueprintSave(t *testing.T) {
	dir := testSavesDir(t)
	other := readSave(t, dir, "GUNDAMBREAKER4-992448ae.sav")
	hsu0 := readSave(t, dir, "GUNDAMBREAKER4_-_Copy__2.sav")

	libDir := t.TempDir()
	lib := Library{Folder: libDir}
	saveCopy := filepath.Join(t.TempDir(), "GUNDAMBREAKER4.sav")
	if err := os.WriteFile(saveCopy, other, 0o644); err != nil {
		t.Fatal(err)
	}
	added, _, err := lib.importFromSave(saveCopy)
	if err != nil || len(added) != 7 {
		t.Fatalf("取り込み失敗 added=%v err=%v", added, err)
	}
	entries, err := lib.entries(false)
	if err != nil || len(entries) != 7 {
		t.Fatalf("ライブラリ一覧失敗 n=%d err=%v", len(entries), err)
	}
	for _, e := range entries {
		if e.Warning != "" {
			t.Fatalf("正規設計図に警告が付いている: %s %s", e.Name, e.Warning)
		}
	}
	// 連番セーブで最終レコードを削除→書き戻すと元セーブとバイト一致
	before := readSave(t, dir, "GUNDAMBREAKER4-7ae26a02.sav")
	lib2Dir := t.TempDir()
	lib2 := Library{Folder: lib2Dir}
	beforeCopy := filepath.Join(t.TempDir(), "GUNDAMBREAKER4.sav")
	if err := os.WriteFile(beforeCopy, before, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := lib2.importFromSave(beforeCopy); err != nil {
		t.Fatal(err)
	}
	sec, err := locateSection(before)
	if err != nil {
		t.Fatal(err)
	}
	last := sec.Records[len(sec.Records)-1]
	origRaw := before[last.Start:last.End]
	deleted, removed, err := buildDeletedSave(before, sec, len(sec.Records)-1)
	if err != nil || removed.Index != last.Index {
		t.Fatalf("削除失敗 removed=%v err=%v", removed, err)
	}
	if err := os.WriteFile(beforeCopy, deleted, 0o644); err != nil {
		t.Fatal(err)
	}
	entries2, err := lib2.entries(false)
	if err != nil {
		t.Fatal(err)
	}
	var target string
	for _, e := range entries2 {
		raw, err := os.ReadFile(filepath.Join(lib2Dir, e.File))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(raw, origRaw) {
			target = e.File
		}
	}
	if target == "" {
		t.Fatal("削除したレコードがライブラリに無い（レコードのバイト一致失敗）")
	}
	if _, err := lib2.exportToSave(beforeCopy, []string{target}); err != nil {
		t.Fatalf("書き戻し失敗: %v", err)
	}
	restored, err := os.ReadFile(beforeCopy)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(restored, before) {
		t.Fatal("往復後にセーブ全体がバイト一致しない")
	}

	// 設計図0件セーブへ正規設計図を書き戻す
	zeroCopy := filepath.Join(t.TempDir(), "GUNDAMBREAKER4.sav")
	if err := os.WriteFile(zeroCopy, hsu0, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.exportToSave(zeroCopy, []string{entries[0].File}); err != nil {
		t.Fatalf("0件セーブへの書き戻し失敗: %v", err)
	}
	out, err := os.ReadFile(zeroCopy)
	if err != nil {
		t.Fatal(err)
	}
	recs := sectionRecords(t, out)
	if len(recs) != 1 {
		t.Fatalf("書き戻し後1件でない: %d", len(recs))
	}
	if err := validateBlueprintRecordForWriteBack(out[recs[0].Start:recs[0].End]); err != nil {
		t.Fatalf("書き戻したレコードが検証を通らない: %v", err)
	}
}

// 実物: モーション無し現在の機体はライブラリ保存可・警告あり・
// 書き戻し禁止（単体・一括とも、セーブ不変）。
func TestNoMotionCurrentMachineBlocked(t *testing.T) {
	dir := testSavesDir(t)
	hsu0 := readSave(t, dir, "GUNDAMBREAKER4_-_Copy__2.sav")
	raw, _, writable, ok := currentMachineRecordEx(hsu0, "")
	if !ok {
		t.Fatal("現在の機体が読めない")
	}
	if writable {
		t.Fatal("モーション無しが writable になっている")
	}
	if err := validateBlueprintRecordForWriteBack(raw); err == nil {
		t.Fatal("モーション無し合成レコードが検証を通ってしまった")
	}

	libDir := t.TempDir()
	lib := Library{Folder: libDir}
	saveCopy := filepath.Join(t.TempDir(), "GUNDAMBREAKER4.sav")
	if err := os.WriteFile(saveCopy, hsu0, 0o644); err != nil {
		t.Fatal(err)
	}
	name, warning, err := lib.saveCurrentMachine(saveCopy, "")
	if err != nil || name == "" || warning == "" {
		t.Fatalf("ライブラリ保存/警告が想定と違う name=%q warning=%q err=%v", name, warning, err)
	}
	entries, err := lib.entries(false)
	if err != nil || len(entries) != 1 || entries[0].Warning == "" {
		t.Fatalf("ライブラリ警告表示が無い entries=%+v err=%v", entries, err)
	}
	before, _ := os.ReadFile(saveCopy)
	if _, err := lib.exportToSave(saveCopy, []string{entries[0].File}); err == nil {
		t.Fatal("書き戻しが止まらなかった")
	}
	after, _ := os.ReadFile(saveCopy)
	if !bytes.Equal(before, after) {
		t.Fatal("遮断時にセーブが変更されている")
	}
	// 一括（正規1件＋不良1件）でも全体が止まる
	other := readSave(t, dir, "GUNDAMBREAKER4-992448ae.sav")
	otherCopy := filepath.Join(t.TempDir(), "GUNDAMBREAKER4.sav")
	if err := os.WriteFile(otherCopy, other, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := lib.importFromSave(otherCopy); err != nil {
		t.Fatal(err)
	}
	entries, err = lib.entries(false)
	if err != nil {
		t.Fatal(err)
	}
	var good, bad string
	for _, e := range entries {
		if e.Warning == "" {
			good = e.File
		} else {
			bad = e.File
		}
	}
	if good == "" || bad == "" {
		t.Fatalf("正規/不良ファイルが揃っていない good=%q bad=%q", good, bad)
	}
	if _, err := lib.exportToSave(saveCopy, []string{good, bad}); err == nil {
		t.Fatal("一括書き戻しが止まらなかった")
	}
	after, _ = os.ReadFile(saveCopy)
	if !bytes.Equal(before, after) {
		t.Fatal("一括遮断時にセーブが変更されている")
	}
}

// 新規文言が4言語（ja原文＋辞書3言語）で揃い、UIに警告表示の
// 配線があること。
func TestV1036I18nAndUIWiring(t *testing.T) {
	keys := []string{
		"「%s」は書き戻せません（%s）。現在の機体由来の旧ファイルの可能性があります。ゲーム内で設計図として保存し直してから取り込んでください。",
		"この機体はデカール付き／モーション未設定等のため、ライブラリに保存してもセーブへ書き戻せません。ゲーム内で設計図として保存してから取り込んでください。",
		"モーション直前にスキル名が残っています",
		"本体の末尾が設計図の形式になっていません",
		"現在の機体側のデータ（PL_INIT／トレーラー）が含まれています",
		"ヘッダーまたはサムネイルが壊れています",
		"書き戻し不可（現在の機体由来の旧ファイルの可能性）",
		"本体の先頭が設計図の形式になっていません",
		"現在の機体から合成された書き戻し不可のファイルです",
	}
	defer setLang(langJA)
	for _, k := range keys {
		tr, ok := i18nDict[k]
		if !ok {
			t.Fatalf("辞書にない: %q", k)
		}
		for i, v := range tr {
			if v == "" || v == k {
				t.Fatalf("翻訳が空/原文のまま: %q [%d]", k, i)
			}
		}
	}
	for _, lang := range []string{langJA, langEN, langZHHant, langZHHans} {
		if err := setLang(lang); err != nil {
			t.Fatal(err)
		}
		if currentMachineWarning() == "" {
			t.Fatalf("%s: 警告文が空", lang)
		}
	}
	for _, frag := range []string{"e.warning", "r.warning", "wb.disabled=true"} {
		if !strings.Contains(indexHTML, frag) {
			t.Fatalf("UI配線が無い: %s", frag)
		}
	}
}
