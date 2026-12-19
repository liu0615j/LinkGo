package rulesets

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureReleasesEmbeddedRuleSets(t *testing.T) {
	dir := t.TempDir()
	geosite, geoip, err := Ensure(dir)
	if err != nil {
		t.Fatalf("Ensure 出错: %v", err)
	}
	for path, wantSize := range map[string]int64{geosite: 60954, geoip: 36036} {
		st, err := os.Stat(path)
		if err != nil {
			t.Fatalf("规则集应已释放到 %s: %v", path, err)
		}
		if st.Size() != wantSize {
			t.Errorf("%s 大小 %d，期望 %d", path, st.Size(), wantSize)
		}
	}
	if filepath.Dir(geosite) != filepath.Join(dir, "rulesets") {
		t.Errorf("规则集应在数据目录 rulesets/ 下: %s", geosite)
	}
	// 再次 Ensure 复用已有文件，不报错。
	if _, _, err := Ensure(dir); err != nil {
		t.Fatalf("第二次 Ensure 出错: %v", err)
	}
	if _, _, ok := ExistingPaths(dir); !ok {
		t.Error("释放后 ExistingPaths 应为 ok")
	}
}

func TestEnsureOverwritesCorruptedFile(t *testing.T) {
	dir := t.TempDir()
	geosite, _, err := Ensure(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(geosite, []byte("坏掉的规则集"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := ExistingPaths(dir); ok {
		t.Error("文件损坏时 ExistingPaths 不应为 ok")
	}
	if _, _, err := Ensure(dir); err != nil {
		t.Fatalf("Ensure 应覆盖损坏文件: %v", err)
	}
	if _, _, ok := ExistingPaths(dir); !ok {
		t.Error("覆盖后 ExistingPaths 应为 ok")
	}
}

func TestExistingPathsMissing(t *testing.T) {
	if _, _, ok := ExistingPaths(t.TempDir()); ok {
		t.Error("没释放过时 ExistingPaths 不应为 ok")
	}
}
