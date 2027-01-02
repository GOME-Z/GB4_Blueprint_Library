package main

import (
	"bytes"
	"os"
	"testing"
)

// HF_ プレフィックス（フィギュア系パーツ、例 HF_0043/HF_0044 の腕）が
// partIDRe に無く、メイン6件判定に失敗してシェア取り込みが
// 「パーツ情報が不足しています」で弾かれていた（最長設計図
// 「立っちゃったニャオハ」218,898B で実測、2 Jan 2027）。
// 全サンプル112設計図中9件が該当し、全てHF_使用機体だった。
func TestShareRoundTripHFPartsLongest(t *testing.T) {
	src := os.ExpandEnv("$HOME/workspace/user/files/D580DB20-08CA-40A3-82E7-882E1E4557B6-GUNDAMBREAKER4.sav")
	data, err := os.ReadFile(src)
	if err != nil {
		t.Skipf("サンプルなし: %v", err)
	}
	sec, err := locateSection(data)
	if err != nil {
		t.Fatal(err)
	}
	pos := -1
	for i, rec := range sec.Records {
		if rec.Index == 6 {
			pos = i
		}
	}
	if pos < 0 {
		t.Fatal("スロット6なし")
	}
	raw := data[sec.Records[pos].Start:sec.Records[pos].End]
	mains := 0
	for _, b := range partBlocks(raw) {
		if b.mainIdx >= 0 {
			mains++
		}
	}
	if mains != 6 {
		t.Fatalf("メイン件数=%d want 6", mains)
	}
	code, name, err := shareExportSave(src, pos)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	lib := Library{Folder: dir}
	gotName, err := lib.shareImport(code, "")
	if err != nil {
		t.Fatalf("シェア取り込み失敗: %v", err)
	}
	if gotName != name {
		t.Fatalf("名前不一致 %q != %q", gotName, name)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("ライブラリ件数異常: %v %v", entries, err)
	}
	libRaw, err := os.ReadFile(dir + "/" + entries[0].Name())
	if err != nil {
		t.Fatal(err)
	}
	body := func(r []byte) []byte {
		_, nb, _ := fstringName(r, 4)
		off := 8 + nb + 16
		return r[off+i32(r, off-4):]
	}
	if !bytes.Equal(body(libRaw), body(raw)) {
		t.Fatal("往復で本体が一致しない")
	}
	code2, _, err := lib.shareExport(entries[0].Name())
	if err != nil || code2 != code {
		t.Fatalf("再エクスポート不一致: err=%v", err)
	}
}
