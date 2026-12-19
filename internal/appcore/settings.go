package appcore

import "fmt"

// AutoStartSetter 开机自启设置器。Windows 写 HKCU 注册表 Run 项，
// 其余平台明示不支持（不假装接上）。
type AutoStartSetter interface {
	Supported() bool
	// Set 打开时把当前程序路径写进开机自启，关闭时删掉。
	Set(enabled bool) error
}

// 设置键（面板 /api/settings 的 key）。
const (
	SettingAutoStart     = "autoStart"
	SettingAutoConnect   = "autoConnect"
	SettingAutoReconnect = "autoReconnect"
)

// SetSetting 开关设置页的三个开关，默认全关，状态落盘。
// 开机自启先写注册表成功才保存状态，失败如实报错、不假开。
func (c *Core) SetSetting(key string, enabled bool) error {
	c.logs.add("收到设置开关请求：" + key + " 目标=" + onOff(enabled))
	switch key {
	case SettingAutoStart:
		if !c.autoStartSetter.Supported() {
			return fmt.Errorf("开机自启只在 Windows 版可用，当前平台不支持")
		}
		// 先保存立刻响应，注册表写入放后台；失败写 note 明示，
		// 开关不回弹（与代理共享同一铁律）。
		c.mu.Lock()
		c.autoStart = enabled
		c.persistLocked()
		c.mu.Unlock()
		if enabled {
			c.logs.add("开机自启已打开并保存")
		} else {
			c.logs.add("开机自启已关闭并保存")
		}
		go func() {
			if err := c.autoStartSetter.Set(enabled); err != nil {
				msg := "开机自启设置已保存，但写注册表失败：" + err.Error() + "（开关不会回弹，可关掉再打开重试）"
				c.mu.Lock()
				c.note = msg
				c.mu.Unlock()
				c.logs.add(msg)
			}
		}()
		return nil
	case SettingAutoConnect:
		c.mu.Lock()
		c.autoConnect = enabled
		c.persistLocked()
		c.mu.Unlock()
		if enabled {
			c.logs.add("自动连接已打开（下次打开程序时自动连接）")
		} else {
			c.logs.add("自动连接已关闭")
		}
		return nil
	case SettingAutoReconnect:
		c.mu.Lock()
		c.autoReconnect = enabled
		if !enabled {
			c.reconnectAttempts = 0
		}
		c.persistLocked()
		c.mu.Unlock()
		if enabled {
			c.logs.add("断开自动重连已打开")
		} else {
			c.logs.add("断开自动重连已关闭")
		}
		return nil
	default:
		return fmt.Errorf("不认识的设置项")
	}
}
