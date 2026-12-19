// Package linkbridge 是链行 LinkGo（工作名）iOS 版的 gomobile 桥接层：
// Swift 主 App 经它调用 Go 核心做导入解析与配置生成，PacketTunnel
// 扩展经它读共享目录里已生成的 sing-box JSON。
//
// 形态借家链 iosbridge（只借形态，不含谷歌登录/WARP/家宽任何代码）：
//   - 导出 API 只用 gomobile 支持的简单类型（string/bool/[]byte/接口回调）；
//   - 可能失败的操作返回 string：空串 = 成功，非空 = 中文错误原因，
//     或返回 JSON 字符串、其中带 ok/error 字段（结构化结果）；
//   - Configure（主 App，可写）/ ConfigureExtension（扩展，只读）分开。
//
// 本包必须放在仓库根目录、不能挪进 internal/：gomobile 生成的绑定
// 代码在模块外 import 本包，internal 包会被 Go 拒绝（家链 CI 实测）。
//
// 产品边界：软件不内置任何节点/订阅。导入内容全部来自客户自己
// 粘贴/填写的订阅链接、分享链接或配置文件。
//
// 状态声明：导入（internal/configimport）→ 生成（internal/singboxgen）
// 链路已接通并有假数据测试；生成的配置经 iOS 适配（TUN 入站，
// 见 generate.go）写入共享目录。iOS 未签名、未装机、未真机验证
// （tai 未开通 Apple Developer 账号），libbox 内核尚未接入扩展。
package linkbridge

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"linkgo/internal/configimport"
)

// Version 是桥接骨架版本（工作名阶段，与正式版本号无关）。
func Version() string { return "0.1.0-skeleton" }

// EventHandler 接收日志/状态事件（JSON 字符串），Swift 侧可选实现。
type EventHandler interface {
	OnEvent(eventJSON string)
}

type core struct {
	mu       sync.Mutex
	dir      string
	readOnly bool
	// sources 多条导入来源（可单独删除）；profile 是合并视图。
	sources      []configimport.StoredSource
	profile      *configimport.Profile
	skipped      int
	mode         string // rule / global / direct
	selectedNode string
	lastError    string
	// 上次生成的计数（界面明示跳过，design.md §2.4）。
	generatedCount   int
	generateSkipped  []generateSkip
	generateWarnings []string
	eventHandler     EventHandler
}

var g = &core{mode: "rule"}

// SetEventHandler 设置事件回调。传 nil 清除。
func SetEventHandler(h EventHandler) {
	g.mu.Lock()
	g.eventHandler = h
	g.mu.Unlock()
}

func (c *core) emit(eventJSON string) {
	c.mu.Lock()
	h := c.eventHandler
	c.mu.Unlock()
	if h != nil {
		h.OnEvent(eventJSON)
	}
}

// Configure 配置数据目录（Swift 主 App 传入 App Group 容器下的
// linkgo 目录），并读回此前导入保存的 Profile（如有）。
// 重复调用只更新目录并重读。返回空串 = 成功。
func Configure(dataDir string) string { return configure(dataDir, false) }

// ConfigureExtension 扩展进程用：只读共享目录（读 sing-box JSON
// 与状态），不写文件；同时给 Go 运行时设内存上限（见下）。
func ConfigureExtension(dataDir string) string { return configure(dataDir, true) }

func configure(dataDir string, readOnly bool) string {
	dataDir = strings.TrimSpace(dataDir)
	if dataDir == "" {
		return "数据目录为空"
	}
	applyMemoryLimits()
	if !readOnly {
		// 目录里会存客户的订阅/节点凭据，权限收紧到仅本应用。
		if err := os.MkdirAll(dataDir, 0o700); err != nil {
			return "创建数据目录失败：" + err.Error()
		}
	}
	g.mu.Lock()
	g.dir = dataDir
	g.readOnly = readOnly
	g.mu.Unlock()
	if errText := g.loadProfile(); errText != "" {
		// 没有已保存配置不是错误；文件损坏才报。
		return errText
	}
	return ""
}

// applyMemoryLimits 给 Go 运行时设内存软上限，适配 PacketTunnel
// 扩展约 50MB 的内存上限（Apple 未正式公布，超限被 jetsam 直接
// 杀掉、隧道静默断开）：软上限 40MB + 更积极的 GC。
// 思路借家链 iosbridge 的 SetMemoryLimit(40MB)+SetGCPercent(50)。
// 注意：libbox 本身另有 with_low_memory 构建标签与 OOM killer
// 设置（SetupOptions，待锁版本后核对），三者要一起调、真机压测，
// 不能只靠这里。主 App 进程调用也无害（软上限只影响 GC 节奏）。
func applyMemoryLimits() {
	debug.SetMemoryLimit(40 << 20)
	debug.SetGCPercent(50)
}

// profilePath / singBoxConfigPath 是共享目录里的两个文件：
// 主 App 写、扩展读。profile.json 含节点凭据（0600），
// singbox.json 是生成好的内核配置（含凭据，同样 0600）。
func (c *core) profilePath() string { return filepath.Join(c.dir, "profile.json") }
func (c *core) singBoxConfigPath() string {
	return filepath.Join(c.dir, "singbox.json")
}

// SingBoxConfigPath 返回共享目录中 sing-box JSON 的完整路径
// （扩展进程读它起 libbox）。未 Configure 时返回空串。
func SingBoxConfigPath() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.dir == "" {
		return ""
	}
	return g.singBoxConfigPath()
}

// ReadSingBoxConfigJSON 读回已生成的 sing-box JSON 全文。
// 返回 JSON 信封：{"ok":bool,"configJSON":"...","error":"中文原因"}。
func ReadSingBoxConfigJSON() string {
	g.mu.Lock()
	dir := g.dir
	g.mu.Unlock()
	if dir == "" {
		return envelope(false, "", "还没初始化数据目录")
	}
	data, err := os.ReadFile(filepath.Join(dir, "singbox.json"))
	if err != nil {
		return envelope(false, "", "还没有可用的连接配置，请先在主 App 导入节点并生成配置")
	}
	return envelope(true, string(data), "")
}

func (c *core) loadProfile() string {
	c.mu.Lock()
	dir := c.dir
	c.mu.Unlock()
	data, err := os.ReadFile(filepath.Join(dir, "profile.json"))
	if err != nil {
		return "" // 还没导入过，正常空状态
	}
	var saved savedProfile
	if err := json.Unmarshal(data, &saved); err != nil {
		return "已保存的配置损坏，请重新导入"
	}
	c.mu.Lock()
	c.sources = saved.Sources
	if len(c.sources) == 0 && saved.Profile != nil {
		c.sources = []configimport.StoredSource{{ID: "src-legacy", Profile: saved.Profile}}
	}
	c.rebuildProfileLocked()
	c.skipped = saved.Skipped
	if saved.Mode != "" {
		c.mode = saved.Mode
	}
	c.selectedNode = saved.SelectedNode
	c.mu.Unlock()
	return ""
}

type savedProfile struct {
	Sources      []configimport.StoredSource `json:"sources,omitempty"`
	Profile      *configimport.Profile       `json:"profile"`
	Skipped      int                         `json:"skipped"`
	Mode         string                      `json:"mode"`
	SelectedNode string                      `json:"selectedNode"`
}

// saveLocked 把当前 Profile/模式/选中节点落盘。调用方须持 g.mu。
// 只读（扩展）进程不写。文件 0600：含客户节点凭据。
func (c *core) saveLocked() string {
	if c.readOnly || c.dir == "" {
		return ""
	}
	data, err := json.Marshal(savedProfile{
		Sources: c.sources,
		Profile: c.profile, Skipped: c.skipped,
		Mode: c.mode, SelectedNode: c.selectedNode,
	})
	if err != nil {
		return "保存配置失败：" + err.Error()
	}
	tmp := c.profilePath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return "保存配置失败：" + err.Error()
	}
	if err := os.Rename(tmp, c.profilePath()); err != nil {
		return "保存配置失败：" + err.Error()
	}
	return ""
}

func envelope(ok bool, configJSON string, errText string) string {
	out, _ := json.Marshal(map[string]any{
		"ok": ok, "configJSON": configJSON, "error": errText,
	})
	return string(out)
}

// rebuildProfileLocked 由来源列表重建合并视图。调用方须持 g.mu。
func (c *core) rebuildProfileLocked() {
	c.profile = configimport.MergeSources(c.sources)
	c.skipped = 0
	for _, src := range c.sources {
		if src.Profile != nil {
			c.skipped += len(src.Profile.Warnings)
		}
	}
}

func newSourceID() string {
	return fmt.Sprintf("src-%d", time.Now().UnixNano())
}
