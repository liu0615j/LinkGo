//go:build !windows

package appcore

// 非 Windows：不自动改系统代理（明示不支持）。Linux 原型靠手动把
// 浏览器/系统代理指向 mixed 端口验证；Windows 版走注册表实现。
type noopProxySetter struct{}

func platformProxySetter() ProxySetter  { return noopProxySetter{} }
func (noopProxySetter) Supported() bool { return false }
func (noopProxySetter) Apply(string) error {
	return nil
}
func (noopProxySetter) Restore() error { return nil }
