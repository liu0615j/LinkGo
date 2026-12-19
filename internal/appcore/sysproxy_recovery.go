package appcore

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// 系统代理的异常退出恢复。
//
// 正常路径（面板断开/退出程序/Ctrl+C/关控制台窗口）都会走 Restore，
// 不需要这里。这里兜的是没机会清理的死法：任务管理器结束任务、
// 进程崩溃、断电、系统强制关机。那些情况下系统代理还指向
// 127.0.0.1:mixed端口，而引擎已不在，浏览器会全打不开。
//
// 机制：
//   - 连接写系统代理之前，把原值备份到数据目录 proxy-backup.json（0600）；
//     正常恢复成功后删掉备份。恢复失败则保留备份，下次启动再试。
//   - 启动时（引擎还没运行）检查当前系统代理：
//     * 指向本程序端口且 mixed 端口没人监听 = 上次异常退出残留，
//     按备份恢复原值；没有备份（旧版本残留/备份丢了）就关掉系统代理
//     开关（保留服务器地址不动），先让网络恢复，并明示用户。
//     * 指向本程序端口但 mixed 端口有人监听 = 可能另一个实例正在跑，
//     不敢动，只在面板明示。
//     * 没指向我们但备份还在 = 用户已手动改好或原值已恢复，
//     删掉过期备份，不动当前设置。
//
// 边界（如实）：只认我们自己写的那种纯 "127.0.0.1:端口" 形式；
// 用户手动改过 ProxyServer 写法、或别的软件恰好也用同一端口时，
// 不推断、不自动改，靠面板提示与使用说明里的手动恢复步骤。

// proxyBackup 是 proxy-backup.json 的内容：连接前的系统代理原值。
type proxyBackup struct {
	Original ProxyState `json:"original"`
	OurAddr  string     `json:"ourAddr"`
	SavedAt  string     `json:"savedAt"`
}

func (c *Core) proxyBackupPath() string {
	return filepath.Join(c.opts.DataDir, "proxy-backup.json")
}

func (c *Core) mixedAddr() string {
	return "127.0.0.1:" + strconv.Itoa(c.opts.MixedPort)
}

func (c *Core) proxyInspector() (ProxyInspector, bool) {
	if !c.proxy.Supported() {
		return nil, false
	}
	insp, ok := c.proxy.(ProxyInspector)
	return insp, ok
}

// captureProxyBackup 在 Apply 之前把系统代理原值备份到数据目录。
// 备份失败不阻止连接（内存里 Apply 也保存了原值，正常断开照样恢复），
// 只是异常退出后少一层兜底，所以只记日志。
// 当前值已是我们的残留时不覆盖已有备份；没有备份则按「无代理」备份，
// 避免断开时恢复到死地址（见 normalizeOriginal）。
func (c *Core) captureProxyBackup() {
	insp, ok := c.proxyInspector()
	if !ok {
		return
	}
	cur, err := insp.CurrentProxy()
	if err != nil {
		c.logs.add("读当前系统代理失败，异常退出恢复备份没做成：" + err.Error())
		return
	}
	if isOurProxyState(cur, c.mixedAddr()) {
		if _, err := os.Stat(c.proxyBackupPath()); err == nil {
			return // 已有上次的原值备份，别拿残留覆盖它
		}
	}
	backup := proxyBackup{
		Original: normalizeOriginal(cur, c.mixedAddr()),
		OurAddr:  c.mixedAddr(),
		SavedAt:  time.Now().Format(time.RFC3339),
	}
	data, err := json.Marshal(backup)
	if err != nil {
		return
	}
	tmp := c.proxyBackupPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		c.logs.add("备份系统代理原值失败（不影响连接，异常退出后可能要手动恢复）")
		return
	}
	if err := os.Rename(tmp, c.proxyBackupPath()); err != nil {
		c.logs.add("备份系统代理原值失败（不影响连接，异常退出后可能要手动恢复）")
		return
	}
	_ = os.Chmod(c.proxyBackupPath(), 0o600)
}

// clearProxyBackup 在系统代理已确认恢复后删掉备份。
func (c *Core) clearProxyBackup() {
	_ = os.Remove(c.proxyBackupPath())
}

func (c *Core) loadProxyBackup() (proxyBackup, bool) {
	data, err := os.ReadFile(c.proxyBackupPath())
	if err != nil {
		return proxyBackup{}, false
	}
	var backup proxyBackup
	if err := json.Unmarshal(data, &backup); err != nil {
		return proxyBackup{}, false
	}
	return backup, true
}

// mixedPortListening 探测 mixed 端口是否有人监听（另一个实例/孤儿引擎）。
func mixedPortListening(port int) bool {
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 200*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// recoverResidualProxy 启动时检查并恢复上次异常退出残留的系统代理。
// 在 New 里调用，此时本实例引擎还没运行。结果写进 note/proxyNote 与日志，
// 面板首页可见，不静默改用户的系统设置。
func (c *Core) recoverResidualProxy() {
	insp, ok := c.proxyInspector()
	if !ok {
		return
	}
	cur, err := insp.CurrentProxy()
	if err != nil {
		c.logs.add("启动时读系统代理失败，没做残留检查：" + err.Error())
		return
	}
	if !isOurProxyState(cur, c.mixedAddr()) {
		// 没指向我们：备份若还在就是过期的（用户已手动处理），清掉即可。
		if _, has := c.loadProxyBackup(); has {
			c.clearProxyBackup()
			c.logs.add("系统代理已不指向本程序，过期备份已清除")
		}
		return
	}
	if mixedPortListening(c.opts.MixedPort) {
		c.proxyNote = fmt.Sprintf("系统代理正指向本程序端口 %s，且该端口有程序在监听，可能是另一个链行 LinkGo 实例正在运行，本次没有改动系统代理。若不是，请先退出那个实例；网页打不开时按使用说明手动关掉系统代理。", c.mixedAddr())
		c.logs.add(c.proxyNote)
		return
	}
	// 确认残留：引擎没在跑，代理却指向我们。按备份恢复；无备份就关开关。
	if backup, has := c.loadProxyBackup(); has {
		if err := insp.SetProxyState(backup.Original); err != nil {
			c.proxyNote = "发现上次异常退出留下的系统代理（指向 " + c.mixedAddr() + "），但自动恢复失败：" + err.Error() + "。请按使用说明手动关掉系统代理，或重新打开程序再试。"
			c.logs.add(c.proxyNote)
			return
		}
		c.clearProxyBackup()
		c.note = "已自动恢复系统代理：上次程序异常退出时留下了指向本程序的系统代理，现已恢复到连接前的设置。"
		c.logs.add(c.note)
		return
	}
	off := cur
	off.Enabled = false
	off.EnableExists = true
	if err := insp.SetProxyState(off); err != nil {
		c.proxyNote = "发现系统代理指向本程序端口 " + c.mixedAddr() + " 但引擎没在运行，自动关掉失败：" + err.Error() + "。请按使用说明手动关掉系统代理。"
		c.logs.add(c.proxyNote)
		return
	}
	c.note = "已关掉残留的系统代理：它指向本程序端口 " + c.mixedAddr() + " 但引擎没在运行（多半是上次异常退出留下的），现已关闭系统代理开关，网络应恢复正常。"
	c.logs.add(c.note)
}
