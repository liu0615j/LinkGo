//go:build !windows

package appcore

import "fmt"

// 非 Windows：开机自启明示不支持，面板开关点了会如实报错。
type noopAutoStartSetter struct{}

func platformAutoStartSetter() AutoStartSetter { return noopAutoStartSetter{} }
func (noopAutoStartSetter) Supported() bool    { return false }
func (noopAutoStartSetter) Set(bool) error {
	return fmt.Errorf("开机自启只在 Windows 版可用，当前平台不支持")
}
