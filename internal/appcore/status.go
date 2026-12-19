package appcore

import (
	"net"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"

	"linkgo/internal/singboxgen"
)

// Status 是面板状态接口的返回结构（契约见 docs/windows-prototype.md）。
// 不含订阅 URL、节点密码等凭据。
type Status struct {
	State     string `json:"state"`     // disconnected/connecting/connected/failed
	StateText string `json:"stateText"` // 未连接/连接中/已连接/连接失败
	Reason    string `json:"reason,omitempty"`
	Note      string `json:"note,omitempty"`
	Mode      string `json:"mode"` // rule/global/direct
	Share     bool   `json:"share"`
	// 设置页三个开关（默认全关，落盘）。
	AutoStart          bool `json:"autoStart"`
	AutoConnect        bool `json:"autoConnect"`
	AutoReconnect      bool `json:"autoReconnect"`
	AutoStartSupported bool `json:"autoStartSupported"`
	SharePort          int  `json:"sharePort"`
	// ShareAddrs 本机局域网 IPv4 地址:共享端口（开共享时家里其他设备填这个）。
	// 只列私有网段地址；列不到时为空数组，面板明示手动查 IP。
	ShareAddrs []string `json:"shareAddrs"`
	MixedPort  int      `json:"mixedPort"`

	Profile *ProfileInfo `json:"profile"` // nil = 还没有导入
	Nodes   []NodeInfo   `json:"nodes"`
	// SelectedTag 当前选中节点 tag（"auto" = 自动选最快，空 = 第一个可用节点）。
	SelectedTag  string         `json:"selectedTag"`
	CurrentNode  string         `json:"currentNode"`
	Skipped      []SkippedInfo  `json:"skipped"`
	SkippedCount int            `json:"skippedCount"`
	SkipCounts   map[string]int `json:"skipCounts"`
	Warnings     []string       `json:"warnings"`

	// Version/VersionNote 版本与试用说明（面板「关于」明示）。
	Version     string `json:"version"`
	VersionNote string `json:"versionNote"`
	// CanQuit 面板「退出程序」入口是否接入（入口给了 QuitFunc 才为 true）。
	CanQuit bool `json:"canQuit"`

	Engine      EngineInfo `json:"engine"`
	SystemProxy ProxyInfo  `json:"systemProxy"`
	TUN         TUNInfo    `json:"tun"`
	Platform    string     `json:"platform"`
}

// ProfileInfo 是已导入配置的摘要（不含订阅 URL 全文）。
type ProfileInfo struct {
	Name            string `json:"name"`
	Source          string `json:"source"`
	DetectedFormat  string `json:"detectedFormat"`
	NodeCount       int    `json:"nodeCount"`
	HasSubscription bool   `json:"hasSubscription"`
}

// NodeInfo 是节点列表一项（不含凭据）。
type NodeInfo struct {
	Name       string `json:"name"`
	Protocol   string `json:"protocol"`
	Server     string `json:"server"`
	Port       int    `json:"port"`
	Tag        string `json:"tag,omitempty"` // 可用节点才有
	Usable     bool   `json:"usable"`
	SkipReason string `json:"skipReason,omitempty"`
	// DelayState: 空=未测，ok/timeout/failed。DelayMs 仅 ok 时有。
	DelayState string `json:"delayState,omitempty"`
	DelayMs    *int   `json:"delayMs,omitempty"`
}

// SkippedInfo 是被跳过节点及中文原因。
type SkippedInfo struct {
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Category string `json:"category"`
	Reason   string `json:"reason"`
}

// EngineInfo 是 sing-box 引擎可用性。
type EngineInfo struct {
	Available     bool   `json:"available"`
	FileName      string `json:"fileName,omitempty"`
	PinnedVersion string `json:"pinnedVersion"`
}

// ProxyInfo 是系统代理接管状态。
type ProxyInfo struct {
	Supported bool   `json:"supported"`
	Applied   bool   `json:"applied"`
	Note      string `json:"note"`
}

// TUNInfo 明示 TUN 本阶段未接入，不假装可用。
type TUNInfo struct {
	Supported bool   `json:"supported"`
	Note      string `json:"note"`
}

// Status 返回当前状态快照。
func (c *Core) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()

	note := c.note
	if c.proxyNote != "" {
		if note != "" {
			note += "；"
		}
		note += c.proxyNote
	}
	st := Status{
		State:              c.state,
		Reason:             c.reason,
		Note:               note,
		Version:            AppVersion,
		VersionNote:        AppVersionNote,
		CanQuit:            c.opts.QuitFunc != nil,
		Mode:               string(c.mode),
		Share:              c.share,
		AutoStart:          c.autoStart,
		AutoConnect:        c.autoConnect,
		AutoReconnect:      c.autoReconnect,
		AutoStartSupported: c.autoStartSetter.Supported(),
		SharePort:          c.opts.SharePort,
		ShareAddrs:         lanShareAddrs(c.opts.SharePort),
		MixedPort:          c.opts.MixedPort,
		SelectedTag:        c.selectedTag,
		Nodes:              []NodeInfo{},
		Skipped:            []SkippedInfo{},
		SkipCounts:         map[string]int{},
		Warnings:           []string{},
		Platform:           runtime.GOOS,
		TUN:                TUNInfo{Supported: false, Note: "TUN 待接入（本阶段只有系统代理模式）"},
	}
	switch c.state {
	case StateConnected:
		st.StateText = "已连接"
	case StateConnecting:
		st.StateText = "连接中"
	case StateFailed:
		st.StateText = "连接失败"
	default:
		st.StateText = "未连接"
	}

	if c.profile != nil {
		st.Profile = &ProfileInfo{
			Name:            c.profile.Name,
			Source:          string(c.profile.Source),
			DetectedFormat:  string(c.profile.DetectedFormat),
			NodeCount:       len(c.profile.Nodes),
			HasSubscription: c.profile.SourceURL != "",
		}
		st.Warnings = append(st.Warnings, c.profile.Warnings...)
	}

	// 节点可用性：按输入顺序消费 Generated/Skipped 队列（同名节点按顺序对齐）。
	var generated []singboxgen.GeneratedNode
	var skipped []singboxgen.SkippedNode
	if c.genResult != nil {
		generated = c.genResult.Generated
		skipped = c.genResult.Skipped
		for cat, n := range c.genResult.Counts {
			st.SkipCounts[string(cat)] = n
		}
		st.Warnings = append(st.Warnings, c.genResult.Warnings...)
	}
	for _, s := range skipped {
		st.Skipped = append(st.Skipped, SkippedInfo{
			Name: s.Name, Protocol: s.Protocol,
			Category: string(s.Category), Reason: s.Reason,
		})
	}
	st.SkippedCount = len(st.Skipped)

	if c.profile != nil {
		gi, si := 0, 0
		for _, node := range c.profile.Nodes {
			info := NodeInfo{Name: node.Name, Protocol: node.Protocol, Server: node.Server, Port: node.Port}
			if gi < len(generated) && generated[gi].Name == node.Name {
				info.Usable = true
				info.Tag = generated[gi].Tag
				if d, ok := c.delays[info.Tag]; ok {
					info.DelayState = d.state
					if d.state == "ok" {
						ms := d.ms
						info.DelayMs = &ms
					}
				}
				info.Protocol = generated[gi].Protocol
				gi++
			} else if si < len(skipped) && skipped[si].Name == node.Name {
				info.SkipReason = skipped[si].Reason
				si++
			}
			st.Nodes = append(st.Nodes, info)
		}
	}

	// 当前节点显示名。
	switch {
	case c.selectedTag == singboxgen.TagAuto:
		st.CurrentNode = "自动选最快"
	case c.selectedTag != "":
		for _, g := range generated {
			if g.Tag == c.selectedTag {
				st.CurrentNode = g.Name
				break
			}
		}
	case len(generated) > 0:
		st.CurrentNode = generated[0].Name
	}

	enginePath := c.FindEngine()
	st.Engine = EngineInfo{
		Available:     enginePath != "",
		PinnedVersion: PinnedSingBoxVersion,
	}
	if enginePath != "" {
		st.Engine.FileName = filepath.Base(enginePath)
	}

	st.SystemProxy = ProxyInfo{Supported: c.proxy.Supported(), Applied: c.proxyApplied}
	if c.proxy.Supported() {
		st.SystemProxy.Note = "连接时自动设置系统代理，断开自动恢复"
	} else {
		st.SystemProxy.Note = "当前平台不自动设置系统代理（Windows 版会）；可手动把代理设为 127.0.0.1:" + strconv.Itoa(c.opts.MixedPort)
	}
	return st
}

// lanShareAddrs 列出本机私有网段 IPv4 地址拼上共享端口，
// 供面板直接显示「家里其他设备填这个地址」，不用用户自己查 IP。
// 虚拟网卡地址也可能混进来，面板会全列出并提示逐个试。
func lanShareAddrs(port int) []string {
	addrs := []string{}
	ifaces, err := net.InterfaceAddrs()
	if err != nil {
		return addrs
	}
	seen := map[string]bool{}
	for _, a := range ifaces {
		ipnet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip := ipnet.IP.To4()
		if ip == nil || ip.IsLoopback() || !ip.IsPrivate() {
			continue
		}
		addr := ip.String() + ":" + strconv.Itoa(port)
		if !seen[addr] {
			seen[addr] = true
			addrs = append(addrs, addr)
		}
	}
	sort.Strings(addrs)
	return addrs
}
