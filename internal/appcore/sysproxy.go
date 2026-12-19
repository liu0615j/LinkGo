package appcore

import "strings"

// ProxySetter 抽象系统代理的设置/恢复。
// Windows 实现写注册表（sysproxy_windows.go）；其它平台为 no-op 并明示不支持，
// 面板据此提示用户手动设置，不假装已接管。
type ProxySetter interface {
	// Supported 表示本平台是否能自动设置系统代理。
	Supported() bool
	// Apply 保存原值并把系统代理指向 addr（如 127.0.0.1:18080）。
	Apply(addr string) error
	// Restore 恢复 Apply 之前保存的原值。未 Apply 时调用应无害；
	// 恢复失败时须保留已接管状态，允许再次调用 Restore 重试。
	Restore() error
}

// ProxyState 是一份系统代理设置的完整快照（开关 + 服务器地址，
// 以及两项在注册表里是否存在——恢复时不存在的项要删掉而不是写空）。
type ProxyState struct {
	EnableExists   bool   `json:"enableExists"`
	Enabled        bool   `json:"enabled"`
	ServerExists   bool   `json:"serverExists"`
	Server         string `json:"server"`
	OverrideExists bool   `json:"overrideExists"`
	Override       string `json:"override"`
}

// bypassOverride 在原 ProxyOverride 基础上补上本机地址绕过。
// 不补的话，连接后浏览器连面板 127.0.0.1:18767 也可能被送进代理
// （全局模式下被送到远端节点，面板接口全断，大圆圈点不动——
// 2026-12-18 真机两次关不掉，家链同时连接时更明显）。
func bypassOverride(original string) string {
	parts := []string{}
	seen := map[string]bool{}
	for _, part := range strings.Split(original, ";") {
		part = strings.TrimSpace(part)
		if part == "" || seen[strings.ToLower(part)] {
			continue
		}
		seen[strings.ToLower(part)] = true
		parts = append(parts, part)
	}
	for _, want := range []string{"<local>", "127.0.0.1", "localhost"} {
		if !seen[want] {
			parts = append(parts, want)
		}
	}
	return strings.Join(parts, ";")
}

// ProxyInspector 是可选能力：能读出当前系统代理、能按快照整体写回。
// Windows 实现提供；它支撑两件事（见 sysproxy_recovery.go）：
//   - 连接前把原值备份到数据目录，进程被强杀/断电后下次启动能恢复；
//   - 启动时发现系统代理还指向本程序端口（上次异常退出残留）时自动恢复。
type ProxyInspector interface {
	CurrentProxy() (ProxyState, error)
	SetProxyState(ProxyState) error
}

// isOurProxyState 判断当前系统代理是否正指向本程序的 mixed 地址 addr。
// 本程序 Apply 时只写纯 "127.0.0.1:端口" 形式，所以只认这种写法
// （容忍首尾空白与结尾分号）；按协议分开的写法（如 http=...;socks=...）
// 不是我们写的，不推断、不动。
func isOurProxyState(st ProxyState, addr string) bool {
	if !st.Enabled || !st.ServerExists {
		return false
	}
	server := strings.TrimSuffix(strings.TrimSpace(st.Server), ";")
	return server == addr
}

// normalizeOriginal 把「连接前的原值」里指向我们自己的残留纠正为
// 「无代理」。场景：上次异常退出后系统代理还指向本程序端口，
// 本次启动恢复没做成（或端口当时有人监听没敢动），用户直接点连接——
// 这时若把残留当原值存下，断开时就会恢复到一个没人监听的死地址。
func normalizeOriginal(st ProxyState, addr string) ProxyState {
	if isOurProxyState(st, addr) {
		return ProxyState{EnableExists: true, Enabled: false, OverrideExists: st.OverrideExists, Override: st.Override}
	}
	return st
}
