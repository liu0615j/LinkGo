// Package rulesets 内嵌 geosite-cn / geoip-cn 两个 sing-box 二进制
// 规则集（.srs），第一次打开时释放到数据目录，生成配置改用本地
// 规则集（type: local），首次连接不再联网下载。
//
// 为什么内嵌：此前规则模式引用远程 .srs（raw.githubusercontent.com
// 直连下载），国内直连 GitHub raw 大概率失败或久等，首次连接会卡
// 或失败。两个文件合计约 97KB，随程序内嵌的代价很小。
//
// 来源与许可（详见仓库根 THIRD_PARTY_NOTICES.md）：
//   - geosite-cn.srs：SagerNet/sing-geosite 仓库 rule-set 分支，
//     https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-cn.srs
//   - geoip-cn.srs：SagerNet/sing-geoip 仓库 rule-set 分支，
//     https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/geoip-cn.srs
//   - 两仓库均为 GPL-3.0。2026-12-18 下载实测字节数与 SHA256
//     写死在下面，释放前后逐文件校验，不符不使用。
//
// 规则集是分流数据（哪些域名/IP 算国内直连），不是节点/订阅，
// 不含任何出口服务器；软件不内置节点的边界不受影响。
package rulesets

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

//go:embed assets/geosite-cn.srs
var geositeCN []byte

//go:embed assets/geoip-cn.srs
var geoipCN []byte

type embeddedRuleSet struct {
	name   string
	data   []byte
	sha256 string
}

var embedded = []embeddedRuleSet{
	{
		name:   "geosite-cn.srs",
		data:   geositeCN,
		sha256: "8b2890500fe029846c30f1e58f594ddd6fc75f75c4e887b04a52ef113a3f47fd",
	},
	{
		name:   "geoip-cn.srs",
		data:   geoipCN,
		sha256: "d6e50145ad38551756968453daa4477a4b8446870db93d4720fe1a2e5a390592",
	},
}

// Dir 返回规则集在数据目录下的释放目录。
func Dir(dataDir string) string {
	return filepath.Join(dataDir, "rulesets")
}

// Paths 返回释放后的两个规则集文件路径（geosite, geoip），
// 不检查文件是否存在。只读进程（如 iOS 扩展）可先 ExistingPaths
// 确认主程序已释放再引用。
func Paths(dataDir string) (geositePath, geoipPath string) {
	dir := Dir(dataDir)
	return filepath.Join(dir, "geosite-cn.srs"), filepath.Join(dir, "geoip-cn.srs")
}

// ExistingPaths 在两个规则集文件都已存在且哈希正确时返回其路径，
// 否则 ok=false（调用方回退远程规则集或关闭规则集，不假装本地可用）。
func ExistingPaths(dataDir string) (geositePath, geoipPath string, ok bool) {
	for _, f := range embedded {
		dst := filepath.Join(Dir(dataDir), f.name)
		got, err := fileSHA256(dst)
		if err != nil || got != f.sha256 {
			return "", "", false
		}
	}
	geositePath, geoipPath = Paths(dataDir)
	return geositePath, geoipPath, true
}

// Ensure 把内嵌规则集释放到数据目录 rulesets/ 并逐文件校验哈希，
// 返回两个文件的路径。已存在且哈希正确的文件不重写；哈希不对
// （旧版/损坏/被改）则覆盖为内嵌版本。做法参照内嵌引擎
// appcore.EnsureEmbeddedEngine。
func Ensure(dataDir string) (geositePath, geoipPath string, err error) {
	dir := Dir(dataDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", fmt.Errorf("创建规则集目录失败：%v", err)
	}
	for _, f := range embedded {
		sum := sha256.Sum256(f.data)
		if hex.EncodeToString(sum[:]) != f.sha256 {
			return "", "", fmt.Errorf("内嵌规则集校验没通过：%s", f.name)
		}
		dst := filepath.Join(dir, f.name)
		if got, ferr := fileSHA256(dst); ferr == nil && got == f.sha256 {
			continue
		}
		if werr := writeFileAtomic(dst, f.data); werr != nil {
			return "", "", fmt.Errorf("释放规则集 %s 失败：%v", f.name, werr)
		}
		if got, ferr := fileSHA256(dst); ferr != nil || got != f.sha256 {
			return "", "", fmt.Errorf("释放后的规则集校验没通过：%s", f.name)
		}
	}
	geositePath, geoipPath = Paths(dataDir)
	return geositePath, geoipPath, nil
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

func writeFileAtomic(dst string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".linkgo-ruleset-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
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
	// 旧文件哈希已确认不对（对的在调用方就跳过了），删掉不丢可用规则集。
	if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Rename(tmpName, dst)
}
