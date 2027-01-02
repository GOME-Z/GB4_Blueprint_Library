package main

import (
	"os"
	"path/filepath"
	"testing"
)

// v1.0.45: ライブラリジオラマ名は検証済み尾部ヘッダから読む。
// D580サンプルのジオラマレコード先頭側にはサブオブジェクトの
// BP_SM_D_OBJ があり、旧実装（最初の出現から名前取得）では
// 名前が空になっていた。セーブ内表示名と一致することを確認。
func TestLibDioramaNameV1045(t *testing.T) {
	src := "/home/hatch/workspace/user/files/D580DB20-08CA-40A3-82E7-882E1E4557B6-GUNDAMBREAKER4.sav"
	data, err := os.ReadFile(src)
	if err != nil {
		t.Skipf("サンプルなし: %v", err)
	}
	dios := scanDioramas(src)
	if len(dios) == 0 {
		t.Fatal("ジオラマが検出できない")
	}
	dir := t.TempDir()
	for i, d := range dios {
		raw := data[d.start:d.end]
		name := filepath.Join(dir, filepath.Base(src)+string(rune('a'+i))+".gb4dio")
		if err := os.WriteFile(name, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	libs := libDioramas(dir)
	if len(libs) != len(dios) {
		t.Fatalf("libDioramas=%d want %d", len(libs), len(dios))
	}
	byName := map[string]bool{}
	for _, l := range libs {
		if l.Name == "" {
			t.Fatalf("ライブラリジオラマ名が空: %+v", l)
		}
		if l.Size == 0 || l.Added == 0 {
			t.Fatalf("サイズ／追加日時が未設定: %+v", l)
		}
		byName[l.Name] = true
	}
	for _, d := range dios {
		if !byName[d.Name] {
			t.Fatalf("セーブ内ジオラマ名 %q がライブラリ側にない: %v", d.Name, byName)
		}
	}
}

// v1.0.45: 並び替え状態の保存・読込（config.json）。
func TestSortStateRoundTripV1045(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	c := loadAppConfig()
	c.SortMode = "size"
	c.SortDesc = true
	c.ManualOrder = []string{"b.gb4bp", "a.gb4dio"}
	if err := saveAppConfig(c); err != nil {
		t.Fatal(err)
	}
	st := sortState()
	if st.Mode != "size" || !st.Desc || len(st.Order) != 2 || st.Order[0] != "b.gb4bp" {
		t.Fatalf("sortState=%+v", st)
	}
}
