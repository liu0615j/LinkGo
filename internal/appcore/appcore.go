// Package appcore 是链行 LinkGo 的本地应用核心：状态、导入、配置生成、
// sing-box 子进程管理、数据目录持久化与面板 HTTP API。
//
// 边界（见 docs/design.md）：
//   - 软件不内置任何节点/订阅；节点只来自用户导入（粘贴文本或用户填入的订阅 URL）。
//   - 订阅 URL 只在用户导入时访问该地址本身；订阅 URL 与节点密码只存本机
//     数据目录（0600），不进日志、不进状态接口。
//   - 状态如实：引擎起不来/意外退出就是「失败」并给中文原因，不假绿。
package appcore

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"linkgo/internal/configimport"
	"linkgo/internal/rulesets"
	"linkgo/internal/singboxgen"
)

// 连接状态。
const (
	StateDisconnected = "disconnected"
	StateConnecting   = "connecting"
	StateConnected    = "connected"
	StateFailed       = "failed"
)

// 默认端口。面板端口避开家链 8767；mixed/共享与 singboxgen 默认一致。
const (
	DefaultPanelPort = 18767
)

// AppVersion 是本程序版本号。Windows 单文件试用版（引擎与
// 规则集内嵌，免解压、首次连接不联网下载规则集）：工作名
// 「链行 LinkGo」，面板「关于」明示试用状态。
// 0.1.22 修连接后导入第二条订阅超时；0.1.23 再兼容
// edgetunnel 等现成订阅项目的返回格式，并修长错误提示遮屏；
// 0.1.24 Windows 改独立窗口打开面板，不再用 Edge 浏览器；
// 0.1.25 独立窗口默认小一点、可拖边缩小并记住上次大小；
// 0.1.26 默认宽度再减少四分之一（690，高度不变）并记住位置；
// 0.1.27 记住的旧宽度升级时也一次性变窄，避免旧大小盖住新默认；
// 0.1.28 宽度再减少三分之一（460，高度不变）。
const AppVersion = "0.1.28"

// AppVersionNote 是面板明示的版本说明，不假装已真机验证。
const AppVersionNote = "试用版（独立窗口默认更窄、记住大小和位置；未经 Windows 真机验证）"

// Options 是 Core 的构造选项。零值可用（数据目录须给，或用 DefaultDataDir）。
type Options struct {
	// DataDir 数据目录（profile、生成的配置、缓存都放这里）。必填。
	DataDir string
	// EnginePath sing-box 二进制路径。空时按顺序找：环境变量
	// LINKGO_SINGBOX_PATH、数据目录、程序同目录、PATH。
	EnginePath string
	// MixedPort 本地 mixed 入站端口，0 = singboxgen.DefaultMixedPort。
	MixedPort int
	// SharePort 局域网共享端口，0 = singboxgen.DefaultLANSharePort。
	SharePort int
	// DisableRuleSets 关闭规则集（离线/验证用；默认开且用内嵌本地
	// 规则集，见 singboxgen/rulesets 说明）。
	DisableRuleSets bool
	// Fetcher 订阅抓取器，nil 用默认。
	Fetcher *configimport.Fetcher
	// SystemProxy 系统代理设置器，nil 用平台实现（Windows 写注册表，其余 no-op）。
	SystemProxy ProxySetter
	// StartTimeout 等引擎 mixed 端口监听的超时，0 = 10s。
	StartTimeout time.Duration
	// AutoStart 开机自启设置器，nil 用平台实现（Windows 写注册表 Run 项）。
	AutoStart AutoStartSetter
	// RestartTimeout 设置变更后后台重启引擎的超时，0 = 30s。
	// 超时只明示提示，开关已保存的值不回弹。
	RestartTimeout time.Duration
	// ReconnectDelays 断开自动重连的等待间隔（测试注入用），
	// nil 用默认 2s/5s/10s，最多重连 3 次。
	ReconnectDelays []time.Duration
	// QuitFunc 面板点「退出程序」时调用（恢复系统代理+停引擎之后），
	// 由入口负责关 HTTP 服务并结束进程。nil 时退出入口明示未接入。
	QuitFunc func()
}

// persistedState 是落盘的状态（state.json，0600）。
// Profile 里含订阅 URL 与节点凭据，只存本机、绝不进日志。
type persistedState struct {
	// Sources 是多条导入来源（每个订阅/手动导入一条，可单独删除）。
	Sources []configimport.StoredSource `json:"sources,omitempty"`
	// Profile 旧版单配置字段：读时迁移成一条来源；写时放合并结果
	// 供旧版降级读取（多来源时不含订阅链接）。
	Profile       *configimport.Profile `json:"profile,omitempty"`
	Mode          string                `json:"mode"`
	Share         bool                  `json:"share"`
	SelectedTag   string                `json:"selectedTag,omitempty"`
	AutoStart     bool                  `json:"autoStart,omitempty"`
	AutoConnect   bool                  `json:"autoConnect,omitempty"`
	AutoReconnect bool                  `json:"autoReconnect,omitempty"`
}

// Core 是应用核心。所有方法并发安全。
type Core struct {
	opts Options

	// opMu 串行化连接与设置变更（连接/切模式/共享/选节点/导入）：
	// 重启引擎要几秒，期间再点开关必须排队等这次重启完再按最新
	// 状态生效，否则开关显示与引擎实际配置会对不上（2026-12-18
	// 真机「代理共享关不掉」）。断开不拿 opMu，用户随时能关；
	// 靠 userGen 让进行中的重启/自动重连在用户断开后作废。
	opMu sync.Mutex

	mu sync.Mutex
	// sources 多条导入来源；profile 是它们的合并视图（生成配置/
	// 展示节点用），由 rebuildProfileLocked 维护。
	sources       []configimport.StoredSource
	profile       *configimport.Profile
	mode          singboxgen.Mode
	share         bool
	selectedTag   string
	autoStart     bool
	autoConnect   bool
	autoReconnect bool
	// userGen 用户主动断开/清除时递增，作废排队中的重启与自动重连。
	userGen int
	// restartGen/restartPending 后台异步重启的代次与合并标记：
	// 开关请求先保存立刻响应，重启在后台跑，连点只跑最新一次。
	restartGen     int
	restartPending bool
	// shuttingDown 退出清理中，不再自动重连。
	shuttingDown bool
	// connectedAt 最近一次连接成功时刻；稳定运行满 60 秒后引擎
	// 再意外退出，自动重连次数重新计数。
	connectedAt       time.Time
	reconnectAttempts int

	state  string
	reason string // 失败中文原因（state=failed 时）
	note   string // 非致命提示（如系统代理设置失败、残留已自动恢复）
	// proxyNote 是系统代理异常的持久提示（残留没恢复成/恢复失败），
	// 不随连接/断开清掉，直到系统代理确认恢复正常才清。
	proxyNote string

	// 最近一次 Generate 的结果（节点可用性/跳过计数），导入与设置变更时刷新。
	genResult *singboxgen.Result
	genErr    error

	autoStartSetter AutoStartSetter

	engine  *engineProc
	connGen int // 连接代次：连接中途断开时作废这次连接
	proxy   ProxySetter
	// proxyApplied 表示已把系统代理指向我们，断开/退出时须恢复。
	proxyApplied bool

	// 本地规则集路径（内嵌释放后填）；为空表示释放失败，
	// 生成配置回退远程规则集并在 note/日志明示，不假装本地可用。
	geositeCNPath string
	geoipCNPath   string

	// delays 最近一次测延迟结果（tag -> 结果），导入新配置时清空。
	delays map[string]delayResult

	logs       *logBuffer
	engineLogs *logBuffer
}

// New 创建 Core 并从数据目录恢复上次导入的 profile 与设置。
func New(opts Options) (*Core, error) {
	if opts.DataDir == "" {
		return nil, fmt.Errorf("数据目录不能为空")
	}
	if err := os.MkdirAll(opts.DataDir, 0o700); err != nil {
		return nil, fmt.Errorf("创建数据目录失败：%v", err)
	}
	if opts.MixedPort == 0 {
		opts.MixedPort = singboxgen.DefaultMixedPort
	}
	if opts.SharePort == 0 {
		opts.SharePort = singboxgen.DefaultLANSharePort
	}
	if opts.StartTimeout <= 0 {
		opts.StartTimeout = 10 * time.Second
	}
	if opts.RestartTimeout <= 0 {
		opts.RestartTimeout = 30 * time.Second
	}
	c := &Core{
		opts:       opts,
		mode:       singboxgen.ModeRule,
		state:      StateDisconnected,
		logs:       newLogBuffer(200),
		engineLogs: newLogBuffer(200),
	}
	c.proxy = opts.SystemProxy
	if c.proxy == nil {
		c.proxy = platformProxySetter()
	}
	c.autoStartSetter = opts.AutoStart
	if c.autoStartSetter == nil {
		c.autoStartSetter = platformAutoStartSetter()
	}
	// 规则集内嵌释放：第一次打开就把 geosite-cn/geoip-cn 放到
	// 数据目录，生成配置用本地规则集，首次连接不联网下载
	// （此前远程下载在国内直连 raw 大概率失败/久等）。
	// 释放失败不拦面板打开：回退远程规则集并明示。
	if !opts.DisableRuleSets {
		geositePath, geoipPath, rerr := rulesets.Ensure(opts.DataDir)
		if rerr != nil {
			c.note = "本地规则集准备失败，连接时将改用远程规则集下载（可能较慢或失败）：" + rerr.Error()
			c.logs.add(c.note)
		} else {
			c.geositeCNPath = geositePath
			c.geoipCNPath = geoipPath
		}
	}
	c.loadPersisted()
	if c.autoStart && c.autoStartSetter.Supported() {
		// 开机自启开着时把注册表里的程序路径刷成当前 exe 路径：
		// 用户把 exe 挪了位置/换了新版文件名，自启不至于指向旧文件。
		if err := c.autoStartSetter.Set(true); err != nil {
			c.note = "开机自启路径刷新失败：" + err.Error() + "（可在设置里关掉再打开重试）"
			c.logs.add(c.note)
		}
	}
	c.refreshGenerateLocked()
	// 启动残留检查：上次强杀/断电可能把系统代理留在指向我们的状态，
	// 引擎没跑时自动恢复（见 sysproxy_recovery.go）。
	c.recoverResidualProxy()
	return c, nil
}

// DefaultDataDir 返回默认数据目录：Windows 用 %LOCALAPPDATA%\LinkGo，
// 其余用用户配置目录下的 linkgo。与家链数据目录分离。
func DefaultDataDir() (string, error) {
	if runtime.GOOS == "windows" {
		if base := os.Getenv("LOCALAPPDATA"); base != "" {
			return filepath.Join(base, "LinkGo"), nil
		}
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "linkgo"), nil
}

func (c *Core) statePath() string  { return filepath.Join(c.opts.DataDir, "state.json") }
func (c *Core) configPath() string { return filepath.Join(c.opts.DataDir, "sing-box.json") }
func (c *Core) cachePath() string  { return filepath.Join(c.opts.DataDir, "cache.db") }

func (c *Core) loadPersisted() {
	data, err := os.ReadFile(c.statePath())
	if err != nil {
		return
	}
	var ps persistedState
	if err := json.Unmarshal(data, &ps); err != nil {
		c.logs.add("上次保存的配置读不出来，已忽略（不影响重新导入）")
		return
	}
	c.sources = ps.Sources
	if len(c.sources) == 0 && ps.Profile != nil {
		// 旧版单配置迁移成一条来源，节点保留、可单独删除。
		c.sources = []configimport.StoredSource{{ID: "src-legacy", Profile: ps.Profile}}
	}
	c.rebuildProfileLocked()
	if m := singboxgen.Mode(ps.Mode); m == singboxgen.ModeRule || m == singboxgen.ModeGlobal || m == singboxgen.ModeDirect {
		c.mode = m
	}
	c.share = ps.Share
	c.selectedTag = ps.SelectedTag
	c.autoStart = ps.AutoStart
	c.autoConnect = ps.AutoConnect
	c.autoReconnect = ps.AutoReconnect
}

// persistLocked 落盘当前 profile/设置。调用方须持锁。
func (c *Core) persistLocked() {
	ps := persistedState{
		Sources:       c.sources,
		Profile:       c.profile,
		Mode:          string(c.mode),
		Share:         c.share,
		SelectedTag:   c.selectedTag,
		AutoStart:     c.autoStart,
		AutoConnect:   c.autoConnect,
		AutoReconnect: c.autoReconnect,
	}
	data, err := json.Marshal(ps)
	if err != nil {
		c.logs.add("保存配置失败")
		return
	}
	tmp := c.statePath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		c.logs.add("保存配置失败")
		return
	}
	if err := os.Rename(tmp, c.statePath()); err != nil {
		c.logs.add("保存配置失败")
		return
	}
	// Rename 后权限以 tmp 的 0600 为准；再保险设一次（Windows 上为 no-op 语义）。
	_ = os.Chmod(c.statePath(), 0o600)
}

// refreshGenerateLocked 用当前 profile/设置试生成一次，刷新节点可用性与
// 跳过计数（不写文件、不起引擎）。调用方须持锁（New 阶段除外）。
func (c *Core) refreshGenerateLocked() {
	c.genResult = nil
	c.genErr = nil
	if c.profile == nil || len(c.profile.Nodes) == 0 {
		return
	}
	res, err := singboxgen.Generate(c.profile.Nodes, c.genOptionsLocked())
	c.genResult = &res
	c.genErr = err
	if err == nil {
		// 选中的节点若已不存在，回退到第一个可用节点。
		if c.selectedTag != "" && c.selectedTag != singboxgen.TagAuto {
			found := false
			for _, g := range res.Generated {
				if g.Tag == c.selectedTag {
					found = true
					break
				}
			}
			if !found {
				c.selectedTag = ""
			}
		}
	}
}

func (c *Core) genOptionsLocked() singboxgen.Options {
	return singboxgen.Options{
		Mode:            c.mode,
		MixedPort:       c.opts.MixedPort,
		LANShare:        c.share,
		LANSharePort:    c.opts.SharePort,
		SelectedTag:     c.selectedTag,
		DisableRuleSets: c.opts.DisableRuleSets,
		GeositeCNPath:   c.geositeCNPath,
		GeoIPCNPath:     c.geoipCNPath,
		CacheFilePath:   c.cachePath(),
		LogLevel:        "warn", // 引擎只记警告以上，连接 INFO 不刷屏
	}
}

// ImportText 导入粘贴文本（Clash YAML / base64 列表 / 节点链接）。
func (c *Core) ImportText(name, text string) error {
	profile, err := configimport.ParseContent(name, []byte(text))
	if err != nil {
		return err
	}
	return c.adoptProfile(profile)
}

// subscriptionFetcher 组装这次导入/更新用的抓取器。
//
// 连接后系统代理指向链行自己（127.0.0.1:mixed端口）。这时导入
// 第二条订阅若先经自己出去，节点到不了订阅服务器就会超时
// （2026-12-31 真机回报「只能导入一个链接，再导提示超时」）。
// 所以把自己地址和连接前的原系统代理（proxy-backup.json 里
// 备份的原值）告诉抓取器：它会先走原路、再直连，自己排最后。
// 没连接时不把自己加成兜底路，避免订阅链接发给占了同一端口
// 的别的程序。调用方不持 c.mu。
func (c *Core) subscriptionFetcher() *configimport.Fetcher {
	var f configimport.Fetcher
	if c.opts.Fetcher != nil {
		f = *c.opts.Fetcher
	}
	if f.SelfProxyAddr == "" {
		f.SelfProxyAddr = c.mixedAddr()
	}
	c.mu.Lock()
	running := c.proxyApplied || c.state == StateConnected || c.state == StateConnecting
	c.mu.Unlock()
	if running {
		f.SelfProxyRunning = true
	}
	if f.OriginalProxyServer == "" {
		if backup, ok := c.loadProxyBackup(); ok &&
			backup.Original.Enabled && backup.Original.ServerExists {
			f.OriginalProxyServer = backup.Original.Server
		}
	}
	return &f
}

// ImportURL 抓取用户填入的订阅 URL 并导入。只访问这一个地址。
func (c *Core) ImportURL(ctx context.Context, subscriptionURL string) error {
	profile, err := c.subscriptionFetcher().FetchSubscription(ctx, subscriptionURL)
	if err != nil {
		return err
	}
	return c.adoptProfile(profile)
}

// rebuildProfileLocked 由来源列表重建合并视图。调用方须持锁。
func (c *Core) rebuildProfileLocked() {
	c.profile = configimport.MergeSources(c.sources)
}

func newSourceID() string {
	return fmt.Sprintf("src-%d", time.Now().UnixNano())
}

// adoptProfile 并入一条新导入：同一订阅链接重复导入刷新该条，
// 手动粘贴新增一条；已有订阅/节点保留，不再整体覆盖。
func (c *Core) adoptProfile(profile *configimport.Profile) error {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	c.mu.Lock()
	wasConnected := c.state == StateConnected || c.state == StateConnecting
	c.sources = configimport.UpsertSource(c.sources, profile, newSourceID)
	c.rebuildProfileLocked()
	c.delays = nil
	c.refreshGenerateLocked()
	c.persistLocked()
	// 日志只记节点数，不记订阅 URL/节点凭据。
	c.logs.add(fmt.Sprintf("导入完成：%d 个节点（共 %d 条订阅/配置）",
		len(profile.Nodes), len(c.sources)))
	c.mu.Unlock()
	if wasConnected {
		// 换了节点列表，旧引擎配置已过期：重启使新配置生效，失败如实报。
		if err := c.restartEngine("导入新配置后重新连接"); err != nil {
			return fmt.Errorf("新配置已导入并保存，但重新连接失败：%v（点大圆圈可重试连接）", err)
		}
	}
	return nil
}

// UpdateSource 重新抓取一条订阅刷新节点（长按菜单「更新」）。
// 手动导入没有链接，如实报错。抓取失败保留旧节点不动。
func (c *Core) UpdateSource(ctx context.Context, id string) error {
	c.mu.Lock()
	var subURL, label string
	for _, src := range c.sources {
		if src.ID == id && src.Profile != nil {
			subURL = src.Profile.SourceURL
			label = configimport.SourceLabel(src.Profile)
		}
	}
	c.mu.Unlock()
	if label == "" {
		return fmt.Errorf("这条订阅已经不在了，请刷新页面再看")
	}
	if strings.TrimSpace(subURL) == "" {
		return fmt.Errorf("手动导入的没有订阅链接，不能更新；要换节点请重新粘贴导入")
	}
	profile, err := c.subscriptionFetcher().FetchSubscription(ctx, subURL)
	if err != nil {
		return err
	}
	// 同链接 upsert 即刷新这一条、保留 ID；连接中会重启生效。
	if err := c.adoptProfile(profile); err != nil {
		return err
	}
	c.logs.add(fmt.Sprintf("已更新订阅（%s）：%d 个节点", label, len(profile.Nodes)))
	return nil
}

// DeleteSource 删除一条订阅/手动导入：它的节点一并移除，其他条
// 不受影响。选中节点被删时回自动选择（refreshGenerateLocked
// 校验）；连接中删除后还有节点就重启引擎生效，一条不剩就断开。
// 日志只记脱敏标识，不记订阅链接。
func (c *Core) DeleteSource(id string) error {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	c.mu.Lock()
	idx := -1
	for i, src := range c.sources {
		if src.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		c.mu.Unlock()
		return fmt.Errorf("这条订阅已经不在了，请刷新页面再看")
	}
	label := configimport.SourceLabel(c.sources[idx].Profile)
	wasConnected := c.state == StateConnected || c.state == StateConnecting
	c.sources = append(c.sources[:idx], c.sources[idx+1:]...)
	c.rebuildProfileLocked()
	c.delays = nil
	c.refreshGenerateLocked()
	c.persistLocked()
	remaining := 0
	if c.profile != nil {
		remaining = len(c.profile.Nodes)
	}
	c.logs.add(fmt.Sprintf("已删除一条订阅/配置（%s），还剩 %d 个节点", label, remaining))
	c.mu.Unlock()
	if !wasConnected {
		return nil
	}
	if remaining == 0 {
		c.mu.Lock()
		c.userGen++
		c.reconnectAttempts = 0
		c.mu.Unlock()
		if err := c.disconnectInternal(); err != nil {
			return err
		}
		c.mu.Lock()
		c.note = "订阅已删除，没有节点了，已断开连接"
		c.mu.Unlock()
		return nil
	}
	if err := c.restartEngine("删除订阅后重新连接"); err != nil {
		return fmt.Errorf("订阅已删除，但重新连接失败：%v（点大圆圈可重试连接）", err)
	}
	return nil
}

// ClearProfile 清除全部已导入配置（断开连接并删掉所有订阅/节点）。
func (c *Core) ClearProfile() error {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	c.mu.Lock()
	c.sources = nil
	c.profile = nil
	c.selectedTag = ""
	c.delays = nil
	c.userGen++
	c.reconnectAttempts = 0
	c.refreshGenerateLocked()
	c.persistLocked()
	c.mu.Unlock()
	return c.disconnectInternal()
}

// SetMode 切换分流模式（rule/global/direct）。先保存立刻响应，
// 已连接时后台重启引擎生效，重启卡住/失败不挡面板、不回弹。
func (c *Core) SetMode(mode string) error {
	m := singboxgen.Mode(strings.TrimSpace(mode))
	if m != singboxgen.ModeRule && m != singboxgen.ModeGlobal && m != singboxgen.ModeDirect {
		return fmt.Errorf("模式不对，应为 rule / global / direct")
	}
	c.logs.add("收到模式切换请求：目标=" + string(m))
	c.mu.Lock()
	changed := c.mode != m
	c.mode = m
	c.refreshGenerateLocked()
	c.persistLocked()
	connected := c.state == StateConnected || c.state == StateConnecting
	c.mu.Unlock()
	if changed && connected {
		c.scheduleRestart("切换模式后重新连接")
	}
	return nil
}

// SetShare 开关局域网代理共享。铁律：先保存目标值并立刻响应，
// 引擎重启放后台异步（有超时）；重启卡住/失败不回弹开关，
// 状态 note 明示。2026-12-18 真机 0.1.14 请求到了程序但同步
// 重启/opMu 排队挡住响应，开关看着关不掉。
func (c *Core) SetShare(enabled bool) error {
	c.logs.add("收到代理共享开关请求：目标=" + onOff(enabled))
	c.mu.Lock()
	changed := c.share != enabled
	c.share = enabled
	c.refreshGenerateLocked()
	c.persistLocked()
	connected := c.state == StateConnected || c.state == StateConnecting
	c.mu.Unlock()
	if enabled {
		c.logs.add("代理共享已打开并保存")
	} else {
		c.logs.add("代理共享已关闭并保存")
	}
	if changed && connected {
		c.scheduleRestart("切换代理共享后重新连接")
	}
	return nil
}

func onOff(b bool) string {
	if b {
		return "开"
	}
	return "关"
}

// SelectNode 选中节点（tag 来自状态接口；"auto" 表示自动选最快）。
// 已连接时重启引擎生效。
func (c *Core) SelectNode(tag string) error {
	tag = strings.TrimSpace(tag)
	c.logs.add("收到选节点请求：目标=" + tag)
	c.mu.Lock()
	if c.genResult == nil {
		c.mu.Unlock()
		return fmt.Errorf("还没有可用节点，请先导入")
	}
	if tag != singboxgen.TagAuto {
		found := false
		for _, g := range c.genResult.Generated {
			if g.Tag == tag {
				found = true
				break
			}
		}
		if !found {
			c.mu.Unlock()
			return fmt.Errorf("这个节点不可用或不存在，请重新选择")
		}
	}
	changed := c.selectedTag != tag
	c.selectedTag = tag
	c.refreshGenerateLocked()
	c.persistLocked()
	connected := c.state == StateConnected || c.state == StateConnecting
	c.mu.Unlock()
	if changed && connected {
		c.scheduleRestart("切换节点后重新连接")
	}
	return nil
}

// Connect 生成配置、校验并启动 sing-box 子进程，成功后（Windows）写系统代理。
// 手动连接拿 opMu 排队（等进行中的重启/设置变更完成），并重置
// 自动重连计数。
func (c *Core) Connect() error {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	c.mu.Lock()
	c.reconnectAttempts = 0
	c.mu.Unlock()
	return c.connectInternal()
}

// connectInternal 实际连接。调用方须持 opMu。
func (c *Core) connectInternal() error {
	c.mu.Lock()
	if c.state == StateConnected || c.state == StateConnecting {
		c.mu.Unlock()
		return nil
	}
	if c.profile == nil || len(c.profile.Nodes) == 0 {
		c.mu.Unlock()
		return fmt.Errorf("还没有节点，导入你自己的订阅或节点后再连接")
	}
	c.state = StateConnecting
	c.reason = ""
	c.note = ""
	c.connGen++
	gen := c.connGen
	nodes := c.profile.Nodes
	genOpts := c.genOptionsLocked()
	c.mu.Unlock()

	err := c.startEngine(nodes, genOpts)
	c.mu.Lock()
	if gen != c.connGen {
		// 连接中途用户点了断开：这次连接作废，不假绿也不报失败。
		if eng := c.engine; eng != nil {
			c.engine = nil
			go eng.stop()
		}
		c.mu.Unlock()
		return nil
	}
	if err != nil {
		c.state = StateFailed
		c.reason = err.Error()
		c.logs.add("连接失败：" + err.Error())
		c.mu.Unlock()
		return err
	}
	if c.engine == nil {
		// 引擎刚起来就意外退出（onEngineExit 已如实置失败），
		// 不能再假绿成已连接。
		if c.state != StateFailed {
			c.state = StateFailed
			c.reason = "引擎启动后马上退出了（看数据页日志）"
		}
		reason := c.reason
		c.mu.Unlock()
		return fmt.Errorf("%s", reason)
	}
	c.state = StateConnected
	c.connectedAt = time.Now()
	c.logs.add("已连接")
	c.mu.Unlock()
	// 系统代理：Windows 写注册表指向 mixed 端口；非 Windows 为 no-op 明示。
	// 不拿着 c.mu 做：写注册表/通知 WinINet 若卡住，状态查询和断开
	// 全会被锁死，面板看起来就是「大圆圈关不掉」（2026-12-18 真机）。
	if c.proxy.Supported() {
		// 写之前把原值备份到数据目录，进程被强杀/断电后下次启动能恢复。
		c.captureProxyBackup()
		if perr := c.proxy.Apply(fmt.Sprintf("127.0.0.1:%d", c.opts.MixedPort)); perr != nil {
			note := "引擎已连接，但系统代理设置失败：" + perr.Error() + "（可手动把系统代理设为 127.0.0.1:" + fmt.Sprint(c.opts.MixedPort) + "）"
			c.mu.Lock()
			if gen == c.connGen {
				c.note = note
			}
			c.mu.Unlock()
			c.logs.add(note)
		} else {
			c.mu.Lock()
			if gen == c.connGen && c.state == StateConnected {
				c.proxyApplied = true
				c.proxyNote = ""
				c.mu.Unlock()
			} else {
				// Apply 期间用户已断开：立刻恢复，不留残留代理。
				c.mu.Unlock()
				_ = c.proxy.Restore()
				c.clearProxyBackup()
			}
		}
	}
	return nil
}

// Disconnect 恢复系统代理并停止引擎。未连接时也安全可调用。
// 不拿 opMu：连接/重启卡住时用户也必须能立刻关掉；同时递增
// userGen，让排队中的重启与自动重连作废，不会断开后又自己连上。
func (c *Core) Disconnect() error {
	c.mu.Lock()
	c.userGen++
	c.reconnectAttempts = 0
	c.mu.Unlock()
	return c.disconnectInternal()
}

// disconnectInternal 实际断开（重启引擎内部也用，不递增 userGen）。
func (c *Core) disconnectInternal() error {
	c.mu.Lock()
	c.connGen++
	eng := c.engine
	c.engine = nil
	applied := c.proxyApplied
	c.proxyApplied = false
	c.state = StateDisconnected
	c.reason = ""
	c.note = ""
	c.mu.Unlock()

	if applied {
		if err := c.proxy.Restore(); err != nil {
			// 恢复失败：保留「已接管」标记与数据目录备份，面板明示，
			// 再次断开/退出会重试，下次启动也会自动恢复。
			msg := "恢复系统代理失败：" + err.Error() + "（可再点一次断开或退出程序重试；若网页打不开，按使用说明手动关掉系统代理）"
			c.mu.Lock()
			c.proxyApplied = true
			c.proxyNote = msg
			c.mu.Unlock()
			c.logs.add(msg)
		} else {
			c.clearProxyBackup()
			c.mu.Lock()
			c.proxyNote = ""
			c.mu.Unlock()
		}
	}
	if eng != nil {
		eng.stop()
		c.logs.add("已断开")
	}
	return nil
}

// scheduleRestart 后台异步重启引擎使最新设置生效。连点合并为
// 最新一次；带超时，超时/失败只写 note 明示，已保存的开关值
// 不回弹。调用方不持 opMu，面板请求立刻能响应。
func (c *Core) scheduleRestart(why string) {
	c.mu.Lock()
	c.restartGen++
	gen := c.restartGen
	userGen := c.userGen
	if c.restartPending {
		c.mu.Unlock()
		c.logs.add(why + "：已有重启在排队，合并为最新设置")
		return
	}
	c.restartPending = true
	c.note = "设置已保存，正在重新连接生效…"
	c.mu.Unlock()
	go c.runScheduledRestart(why, gen, userGen)
}

func (c *Core) runScheduledRestart(why string, gen, userGen int) {
	for {
		done := make(chan error, 1)
		go func() {
			c.opMu.Lock()
			defer c.opMu.Unlock()
			// 排队期间用户断开/退出则作废，不自己连上。
			c.mu.Lock()
			cancelled := c.shuttingDown || c.userGen != userGen ||
				(c.state != StateConnected && c.state != StateConnecting && c.state != StateFailed)
			c.mu.Unlock()
			if cancelled {
				done <- nil
				return
			}
			done <- c.restartEngine(why)
		}()
		var err error
		timedOut := false
		select {
		case err = <-done:
		case <-time.After(c.opts.RestartTimeout):
			timedOut = true
		}
		c.mu.Lock()
		latest := c.restartGen == gen
		if latest {
			c.restartPending = false
		}
		nextGen := c.restartGen
		c.mu.Unlock()
		if timedOut {
			msg := "设置已保存，但重新连接等太久还没完成，开关不会回弹；可等一会儿看状态，或点红色断开后再连接"
			c.mu.Lock()
			c.note = msg
			c.mu.Unlock()
			c.logs.add(msg)
			// 超时后后台重启可能仍在跑；它读的是最新设置，
			// 完成后状态如实。pending 已清，后续开关可再排新重启。
			return
		}
		if err != nil {
			msg := "设置已保存，但重新连接失败：" + err.Error() + "（开关不会回弹，点大圆圈可重试连接）"
			c.mu.Lock()
			c.note = msg
			c.mu.Unlock()
			c.logs.add(msg)
		} else if latest {
			c.mu.Lock()
			if c.state == StateConnected {
				c.note = ""
			}
			c.mu.Unlock()
		}
		if latest {
			return
		}
		// 期间又有新开关请求：按最新设置再重启一次。
		gen = nextGen
		c.mu.Lock()
		userGen = c.userGen
		c.mu.Unlock()
	}
}

// restartEngine 在已连接状态下用最新设置重启引擎；失败则如实进入失败状态。
// 调用方须持 opMu。重启途中用户主动断开（userGen 变了）则不再连上。
func (c *Core) restartEngine(why string) error {
	c.logs.add(why)
	c.mu.Lock()
	gen := c.userGen
	c.mu.Unlock()
	if err := c.disconnectInternal(); err != nil {
		return err
	}
	c.mu.Lock()
	userDisconnected := c.userGen != gen
	c.mu.Unlock()
	if userDisconnected {
		c.logs.add("用户已断开，取消这次重新连接")
		return nil
	}
	return c.connectInternal()
}

// Shutdown 退出清理：恢复系统代理、停引擎。不再自动重连。
func (c *Core) Shutdown() {
	c.mu.Lock()
	c.shuttingDown = true
	c.mu.Unlock()
	_ = c.Disconnect()
}

// onEngineExit 由引擎进程退出回调：若不是主动停止，如实变失败并恢复系统代理。
func (c *Core) onEngineExit(eng *engineProc, err error) {
	c.mu.Lock()
	if c.engine != eng {
		c.mu.Unlock()
		return // 已被主动停止/替换，不处理
	}
	c.engine = nil
	applied := c.proxyApplied
	c.proxyApplied = false
	c.state = StateFailed
	if err != nil {
		c.reason = "引擎意外退出：" + err.Error()
	} else {
		c.reason = "引擎意外退出"
	}
	reason := c.reason
	schedule := false
	var attempt, gen int
	if c.autoReconnect && !c.shuttingDown {
		if !c.connectedAt.IsZero() && time.Since(c.connectedAt) > 60*time.Second {
			c.reconnectAttempts = 0 // 稳定跑过一阵，重新计数
		}
		if c.reconnectAttempts < maxReconnectAttempts {
			c.reconnectAttempts++
			attempt = c.reconnectAttempts
			gen = c.userGen
			schedule = true
			c.note = fmt.Sprintf("引擎意外退出，%s 后自动重连（第 %d/%d 次）",
				c.reconnectDelay(attempt), attempt, maxReconnectAttempts)
		} else {
			c.note = fmt.Sprintf("自动重连 %d 次都没成功，已停下，点大圆圈可手动重试", maxReconnectAttempts)
		}
	}
	c.mu.Unlock()
	if applied {
		if err := c.proxy.Restore(); err != nil {
			msg := "引擎意外退出后恢复系统代理失败：" + err.Error() + "（点断开或退出程序会重试；若网页打不开，按使用说明手动关掉系统代理）"
			c.mu.Lock()
			c.proxyApplied = true
			c.proxyNote = msg
			c.mu.Unlock()
			c.logs.add(msg)
		} else {
			c.clearProxyBackup()
		}
	}
	c.logs.add(reason)
	if schedule {
		go c.autoReconnectLoop(attempt, gen)
	}
}

// maxReconnectAttempts 断开自动重连最多试几次。
const maxReconnectAttempts = 3

func (c *Core) reconnectDelay(attempt int) time.Duration {
	delays := c.opts.ReconnectDelays
	if len(delays) == 0 {
		delays = []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second}
	}
	i := attempt - 1
	if i >= len(delays) {
		i = len(delays) - 1
	}
	if i < 0 {
		i = 0
	}
	return delays[i]
}

// autoReconnectLoop 等一会儿后重连一次。用户主动断开、关掉自动
// 重连或退出程序都会取消；重连本身失败则排下一次（上限 3 次），
// 引擎起来后又意外退出由 onEngineExit 继续排。
func (c *Core) autoReconnectLoop(attempt, gen int) {
	time.Sleep(c.reconnectDelay(attempt))
	c.mu.Lock()
	cancelled := c.shuttingDown || !c.autoReconnect || c.userGen != gen ||
		c.state != StateFailed
	c.mu.Unlock()
	if cancelled {
		return
	}
	c.logs.add(fmt.Sprintf("自动重连第 %d/%d 次…", attempt, maxReconnectAttempts))
	c.opMu.Lock()
	// 排队等 opMu 期间用户可能已断开/手动连接，再核对一次。
	c.mu.Lock()
	cancelled = c.shuttingDown || !c.autoReconnect || c.userGen != gen ||
		c.state != StateFailed
	c.mu.Unlock()
	if cancelled {
		c.opMu.Unlock()
		return
	}
	err := c.connectInternal()
	c.opMu.Unlock()
	if err == nil {
		c.logs.add("自动重连成功")
		return
	}
	c.logs.add("自动重连失败：" + err.Error())
	// 引擎没起来不会有 onEngineExit，自己排下一次。
	c.mu.Lock()
	schedule := false
	var next int
	if c.autoReconnect && !c.shuttingDown && c.userGen == gen &&
		c.reconnectAttempts < maxReconnectAttempts {
		c.reconnectAttempts++
		next = c.reconnectAttempts
		schedule = true
		c.note = fmt.Sprintf("自动重连没成功，%s 后再试（第 %d/%d 次）",
			c.reconnectDelay(next), next, maxReconnectAttempts)
	} else if c.autoReconnect && c.reconnectAttempts >= maxReconnectAttempts {
		c.note = fmt.Sprintf("自动重连 %d 次都没成功，已停下，点大圆圈可手动重试", maxReconnectAttempts)
	}
	c.mu.Unlock()
	if schedule {
		go c.autoReconnectLoop(next, gen)
	}
}

// AutoConnectOnStartup 程序启动后自动连接（设置里开着且已导入节点时）。
// 入口在面板服务起来后调用；没开或没节点就明示跳过，不假装。
func (c *Core) AutoConnectOnStartup() {
	c.mu.Lock()
	enabled := c.autoConnect
	hasNodes := c.profile != nil && len(c.profile.Nodes) > 0
	c.mu.Unlock()
	if !enabled {
		return
	}
	if !hasNodes {
		c.logs.add("自动连接开着，但还没有导入节点，跳过自动连接")
		return
	}
	c.logs.add("自动连接：程序启动后自动连接")
	if err := c.Connect(); err != nil {
		c.logs.add("自动连接失败：" + err.Error())
	}
}

// Logs 返回程序/面板日志尾部（已脱敏：不含订阅 URL/密码）。
// 与引擎日志分开：引擎连接记录再多也刷不掉面板请求行。
func (c *Core) Logs() []string { return c.logs.tail() }

// EngineLogs 返回 sing-box 引擎日志尾部。
func (c *Core) EngineLogs() []string { return c.engineLogs.tail() }
