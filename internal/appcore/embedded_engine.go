package appcore

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// EmbeddedFile 是单文件版程序内嵌的一份引擎文件。Data 可为原文或 gzip
// 压缩内容；SHA256 是解压后内容的哈希，空时按 Data 解压结果自洽校验。
type EmbeddedFile struct {
	Name       string
	Data       []byte
	Gzipped    bool
	SHA256     string
	Executable bool
}

// EnsureEmbeddedEngine 把内嵌的官方 sing-box 引擎释放到数据目录并返回
// sing-box.exe 路径。0.1.0 的 zip 形态在真机上暴露了问题：用户在压缩包
// 里直接双击 LinkGo.exe 时，Windows 只把这一个文件解到临时目录，
// sing-box.exe 不在旁边，连接必然失败。单文件版把引擎带在程序里，
// 第一次打开自动释放、逐文件校验哈希，之后复用，不再依赖解压方式。
func EnsureEmbeddedEngine(dataDir string, files []EmbeddedFile) (string, error) {
	if len(files) == 0 {
		return "", fmt.Errorf("程序里没有内嵌引擎")
	}
	engineDir := filepath.Join(dataDir, "engine", "sing-box-"+PinnedSingBoxVersion)
	if err := os.MkdirAll(engineDir, 0o700); err != nil {
		return "", fmt.Errorf("创建引擎目录失败：%v", err)
	}

	enginePath := ""
	seen := map[string]bool{}
	for _, f := range files {
		if f.Name == "" || f.Name != filepath.Base(f.Name) || strings.ContainsAny(f.Name, `/\`) {
			return "", fmt.Errorf("内嵌引擎文件名不合法：%q", f.Name)
		}
		if seen[f.Name] {
			return "", fmt.Errorf("内嵌引擎文件重复：%s", f.Name)
		}
		seen[f.Name] = true
		if len(f.Data) == 0 {
			return "", fmt.Errorf("内嵌引擎文件为空：%s", f.Name)
		}

		plain, err := embeddedPlain(f)
		if err != nil {
			return "", err
		}
		want := strings.ToLower(strings.TrimSpace(f.SHA256))
		if want == "" {
			sum := sha256.Sum256(plain)
			want = hex.EncodeToString(sum[:])
		} else {
			sum := sha256.Sum256(plain)
			if hex.EncodeToString(sum[:]) != want {
				return "", fmt.Errorf("内嵌引擎文件校验没通过：%s", f.Name)
			}
		}

		dst := filepath.Join(engineDir, f.Name)
		if got, err := fileSHA256(dst); err == nil && got == want {
			if f.Name == engineBinaryName() {
				enginePath = dst
			}
			continue
		}
		if err := writeFileAtomic(dst, plain, f.Executable); err != nil {
			return "", fmt.Errorf("释放引擎文件 %s 失败：%v", f.Name, err)
		}
		if got, err := fileSHA256(dst); err != nil || got != want {
			return "", fmt.Errorf("释放后的引擎文件校验没通过：%s", f.Name)
		}
		if f.Name == engineBinaryName() {
			enginePath = dst
		}
	}
	if enginePath == "" {
		return "", fmt.Errorf("内嵌文件里没有 %s", engineBinaryName())
	}
	return enginePath, nil
}

func embeddedPlain(f EmbeddedFile) ([]byte, error) {
	if !f.Gzipped {
		return f.Data, nil
	}
	r, err := gzip.NewReader(bytes.NewReader(f.Data))
	if err != nil {
		return nil, fmt.Errorf("内嵌引擎文件解压失败：%s", f.Name)
	}
	defer func() { _ = r.Close() }()
	plain, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("内嵌引擎文件解压失败：%s", f.Name)
	}
	return plain, nil
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func writeFileAtomic(dst string, data []byte, executable bool) error {
	mode := os.FileMode(0o600)
	if executable {
		mode = 0o700
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".linkgo-engine-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// Windows 的 Rename 不能覆盖已存在文件；先删旧的再改名。
	// 旧文件哈希已确认不对（对的在调用方就跳过了），删掉不丢可用引擎。
	if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Rename(tmpName, dst)
}
