package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"
	"time"
)

// 合成レコード: ヘッダ（名前・スロット番号・日時・zstdサムネイル）＋本体
func syntheticRecord(name string, index int, bodySize int) []byte {
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, int32(7))
	writeFString(&b, name)
	binary.Write(&b, binary.LittleEndian, int32(index))
	ticks := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC).Unix()*10000000 + 621355968000000000
	binary.Write(&b, binary.LittleEndian, ticks)
	thumb := append(append([]byte{}, zstdMagic...), make([]byte, 100)...)
	binary.Write(&b, binary.LittleEndian, int32(len(thumb)))
	b.Write(thumb)
	b.Write(make([]byte, bodySize))
	return b.Bytes()
}

func syntheticSave(indexes []int) []byte {
	var b bytes.Buffer
	b.WriteString("GVAS")
	b.Write(make([]byte, 64))
	binary.Write(&b, binary.LittleEndian, int32(2))
	binary.Write(&b, binary.LittleEndian, int32(len(indexes)))
	for _, idx := range indexes {
		b.Write(syntheticRecord("テスト", idx, 500))
	}
	b.Write(nextSectionSig)
	b.Write(make([]byte, 64))
	return b.Bytes()
}

func TestLocateSectionSparseIndexes(t *testing.T) {
	// 実物セーブと同じ欠番パターン（5欠番、ファイル順 0,1,2,3,4,7,6）
	data := syntheticSave([]int{0, 1, 2, 3, 4, 7, 6})
	sec, diag, err := locateSectionDiag(data)
	if err != nil {
		t.Fatalf("欠番セーブが読めない: %v (%s)", err, diag)
	}
	want := []int{0, 1, 2, 3, 4, 6, 7}
	got := sectionIndexes(sec)
	if len(got) != len(want) {
		t.Fatalf("件数不一致 got=%v want=%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("スロット番号不一致 got=%v want=%v", got, want)
		}
	}
}

func TestLocateSectionRejectsDuplicateAndHugeIndex(t *testing.T) {
	if _, _, err := locateSectionDiag(syntheticSave([]int{0, 0})); err == nil {
		t.Fatal("重複スロット番号を受け付けてしまった")
	}
	if _, diag, err := locateSectionDiag(syntheticSave([]int{0, 500})); err == nil {
		t.Fatalf("上限超スロット番号を受け付けてしまった diag=%s", diag)
	}
}

func TestExportAssignsFreeIndex(t *testing.T) {
	data := syntheticSave([]int{0, 1, 2, 3, 4, 7, 6})
	sec, err := locateSection(data)
	if err != nil {
		t.Fatal(err)
	}
	out, assigned, err := buildExportedSave(data, sec, [][]byte{syntheticRecord("新規", 0, 400)})
	if err != nil {
		t.Fatal(err)
	}
	if len(assigned) != 1 || assigned[0] != 5 {
		t.Fatalf("空き番号5が割り当てられていない: %v", assigned)
	}
	check, err := locateSection(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(check.Records) != 8 {
		t.Fatalf("書き戻し後8件でない: %d", len(check.Records))
	}
}

func TestDeletePreservesIndexes(t *testing.T) {
	data := syntheticSave([]int{0, 1, 2, 3, 4, 7, 6})
	sec, err := locateSection(data)
	if err != nil {
		t.Fatal(err)
	}
	// 番号順リストの先頭（スロット0）を削除 → 残りは詰め直さない
	out, removed, err := buildDeletedSave(data, sec, 0)
	if err != nil {
		t.Fatal(err)
	}
	if removed.Index != 0 {
		t.Fatalf("削除対象が違う: %d", removed.Index)
	}
	check, err := locateSection(out)
	if err != nil {
		t.Fatal(err)
	}
	want := []int{1, 2, 3, 4, 6, 7}
	got := sectionIndexes(check)
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("削除後に番号が詰め直されている got=%v want=%v", got, want)
		}
	}
	// 削除後に書き戻すと空き番号0が再利用される
	_, assigned, err := buildExportedSave(out, check, [][]byte{syntheticRecord("新規", 0, 400)})
	if err != nil {
		t.Fatal(err)
	}
	if assigned[0] != 0 {
		t.Fatalf("削除で空いた番号0が再利用されていない: %v", assigned)
	}
}

// 実物セーブでの検証（環境変数 GB4_TEST_SAVE にコピーのパスを指定したときだけ）
func TestRealSaveSparse(t *testing.T) {
	path := os.Getenv("GB4_TEST_SAVE")
	if path == "" {
		t.Skip("GB4_TEST_SAVE 未指定")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sec, diag, err := locateSectionDiag(data)
	if err != nil {
		t.Fatalf("実物セーブが読めない: %v (%s)", err, diag)
	}
	t.Logf("実物セーブ: %s", diag)
	for _, r := range sec.Records {
		t.Logf("  スロット%d %s %s size=%d", r.Index, r.Name, ticksToStr(r.Ticks), r.End-r.Start)
	}
	if _, _, ok := currentMachineRecord(data, ""); !ok {
		t.Fatal("現在の機体が読めない")
	}
	// ラウンドトリップ: 1件削除→再パース、1件追加→空き番号割当
	out, removed, err := buildDeletedSave(data, sec, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("削除ラウンドトリップOK removed=スロット%d「%s」", removed.Index, removed.Name)
	sec2, err := locateSection(out)
	if err != nil {
		t.Fatal(err)
	}
	raw := data[sec.Records[0].Start:sec.Records[0].End]
	out2, assigned, err := buildExportedSave(out, sec2, [][]byte{raw})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := locateSection(out2); err != nil {
		t.Fatal(err)
	}
	t.Logf("追加ラウンドトリップOK assigned=%v", assigned)
}
