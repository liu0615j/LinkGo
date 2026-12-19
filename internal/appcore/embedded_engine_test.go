package appcore

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestEnsureEmbeddedEngine(t *testing.T) {
	engine := []byte("fake sing-box binary")
	sum := sha256.Sum256(engine)
	files := []EmbeddedFile{
		{Name: engineBinaryName(), Data: gzipBytes(t, engine), Gzipped: true, SHA256: hex.EncodeToString(sum[:]), Executable: true},
		{Name: "LICENSE-sing-box.txt", Data: []byte("license text")},
	}
	dir := t.TempDir()
	path, err := EnsureEmbeddedEngine(dir, files)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, engine) {
		t.Fatalf("引擎内容不对：%q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "LICENSE-sing-box.txt")); err != nil {
		t.Fatalf("许可证没释放：%v", err)
	}

	// 第二次调用复用已有文件（哈希对就不重写）。
	if _, err := EnsureEmbeddedEngine(dir, files); err != nil {
		t.Fatal(err)
	}

	// 已有文件被改坏时自动重新释放。
	if err := os.WriteFile(path, []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureEmbeddedEngine(dir, files); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(path)
	if !bytes.Equal(got, engine) {
		t.Fatalf("坏引擎没被修复：%q", got)
	}
}

func TestEnsureEmbeddedEngineRejectsBadInput(t *testing.T) {
	dir := t.TempDir()
	if _, err := EnsureEmbeddedEngine(dir, nil); err == nil {
		t.Fatal("空内嵌文件应报错")
	}
	if _, err := EnsureEmbeddedEngine(dir, []EmbeddedFile{{Name: "../evil.exe", Data: []byte("x")}}); err == nil {
		t.Fatal("路径穿越文件名应报错")
	}
	bad := []EmbeddedFile{{Name: engineBinaryName(), Data: []byte("x"), SHA256: strings.Repeat("0", 64)}}
	if _, err := EnsureEmbeddedEngine(dir, bad); err == nil {
		t.Fatal("哈希不符应报错")
	}
	if _, err := EnsureEmbeddedEngine(dir, []EmbeddedFile{{Name: "libcronet.dll", Data: []byte("x")}}); err == nil {
		t.Fatal("没有引擎本体应报错")
	}
}
