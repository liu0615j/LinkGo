//go:build windows

package appcore

import (
	"fmt"
	"os"
)

// Windows 开机自启：HKCU\...\Run 里写一个 "LinkGo" 值指向当前
// exe（带引号防路径空格），关闭时删掉。只影响当前用户，不用管理员。
// 复用 sysproxy_windows.go 的注册表小工具，只用标准库 syscall。

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const autoStartValueName = "LinkGo"

type windowsAutoStartSetter struct{}

func platformAutoStartSetter() AutoStartSetter { return windowsAutoStartSetter{} }

func (windowsAutoStartSetter) Supported() bool { return true }

func (windowsAutoStartSetter) Set(enabled bool) error {
	key, err := openRegKey(runKey)
	if err != nil {
		return fmt.Errorf("打开开机自启注册表失败：%v", err)
	}
	defer closeKey(key)
	if !enabled {
		if err := deleteValue(key, autoStartValueName); err != nil {
			return fmt.Errorf("关闭开机自启失败：%v", err)
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("找不到程序自身路径，没法设置开机自启：%v", err)
	}
	if err := setString(key, autoStartValueName, `"`+exe+`"`); err != nil {
		return fmt.Errorf("设置开机自启失败：%v", err)
	}
	return nil
}
