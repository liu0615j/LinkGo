package linkbridge

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"

	"linkgo/internal/rulesets"
	"linkgo/internal/singboxgen"
)

// 生成结果 JSON（GenerateSingBoxJSON 返回）：
// {"ok":bool,"configJSON":"...","error":"中文原因",
//
//	"generatedCount":N,
//	"skipped":[{"name","protocol","category","reason"}...],
//	"warnings":[...]}
//
// skipped/warnings 必须明示给客户（design.md §2.4）：导入了但
// 内核不支持的节点（XHTTP/SSR 等）不能静默丢弃。
type generateResult struct {
	OK             bool           `json:"ok"`
	ConfigJSON     string         `json:"configJSON,omitempty"`
	Error          string         `json:"error,omitempty"`
	GeneratedCount int            `json:"generatedCount"`
	Skipped        []generateSkip `json:"skipped,omitempty"`
	Warnings       []string       `json:"warnings,omitempty"`
}

type generateSkip struct {
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Category string `json:"category"`
	Reason   string `json:"reason"`
}

func generateResultJSON(r generateResult) string {
	out, _ := json.Marshal(r)
	return string(out)
}

// GenerateSingBoxJSON 用当前 Profile+模式+选中节点生成 sing-box
// JSON（internal/singboxgen），经 iOS 适配后写入共享目录
// singbox.json（扩展进程读它起 libbox）。主 App 在连接前调用；
// 扩展只读进程调用只返回生成结果、不写文件。
func GenerateSingBoxJSON() string {
	g.mu.Lock()
	if g.profile == nil {
		g.mu.Unlock()
		return generateResultJSON(generateResult{
			Error: "还没导入节点，请先导入订阅或分享链接",
		})
	}
	nodes := g.profile.Nodes
	mode, selected := g.mode, g.selectedNode
	readOnly, dir := g.readOnly, g.dir
	g.mu.Unlock()

	opts := singboxgen.Options{
		Mode:        singboxgen.Mode(mode),
		SelectedTag: selected,
		// 扩展内存约 50MB 上限：日志收紧到 warn，少占内存/IO。
		LogLevel: "warn",
	}
	if dir != "" {
		// 规则集/FakeIP 落盘缓存。路径在 App Group 共享目录，
		// 扩展可写（待真机核对）。
		opts.CacheFilePath = filepath.Join(dir, "cache.db")
		// 内嵌本地规则集：主 App 释放到共享目录后用 type: local，
		// 首次连接不联网下载；扩展只读，不写文件，只引用主 App
		// 已释放且哈希正确的文件。释放/校验失败回退远程规则集。
		if readOnly {
			if geositePath, geoipPath, ok := rulesets.ExistingPaths(dir); ok {
				opts.GeositeCNPath = geositePath
				opts.GeoIPCNPath = geoipPath
			}
		} else if geositePath, geoipPath, rerr := rulesets.Ensure(dir); rerr == nil {
			opts.GeositeCNPath = geositePath
			opts.GeoIPCNPath = geoipPath
		}
	}
	res, err := singboxgen.Generate(nodes, opts)
	if err != nil && selected != "" {
		// 选中节点名与出站 tag 可能不一致（重名加后缀、与保留 tag
		// proxy/auto 等撞名）：按生成结果里的名字→tag 映射重试一次。
		for _, gen := range res.Generated {
			if gen.Name == selected && gen.Tag != selected {
				opts.SelectedTag = gen.Tag
				res, err = singboxgen.Generate(nodes, opts)
				break
			}
		}
	}

	skipped := make([]generateSkip, 0, len(res.Skipped))
	for _, sk := range res.Skipped {
		skipped = append(skipped, generateSkip{
			Name: sk.Name, Protocol: sk.Protocol,
			Category: string(sk.Category), Reason: sk.Reason,
		})
	}
	if err != nil {
		g.mu.Lock()
		g.lastError = err.Error()
		g.generatedCount = len(res.Generated)
		g.generateSkipped = skipped
		g.generateWarnings = res.Warnings
		g.mu.Unlock()
		return generateResultJSON(generateResult{
			Error: err.Error(), GeneratedCount: len(res.Generated),
			Skipped: skipped, Warnings: res.Warnings,
		})
	}

	configJSON, errText := adaptForIOS(res.Config)
	if errText != "" {
		return generateResultJSON(generateResult{
			Error: errText, GeneratedCount: len(res.Generated),
			Skipped: skipped, Warnings: res.Warnings,
		})
	}
	if !readOnly && dir != "" {
		// 含节点凭据，0600；先写临时文件再改名，避免扩展读到半份。
		path := filepath.Join(dir, "singbox.json")
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, []byte(configJSON), 0o600); err != nil {
			return generateResultJSON(generateResult{
				Error: "保存连接配置失败：" + err.Error(),
			})
		}
		if err := os.Rename(tmp, path); err != nil {
			return generateResultJSON(generateResult{
				Error: "保存连接配置失败：" + err.Error(),
			})
		}
	}
	g.mu.Lock()
	g.lastError = ""
	g.generatedCount = len(res.Generated)
	g.generateSkipped = skipped
	g.generateWarnings = res.Warnings
	g.mu.Unlock()
	g.emit(`{"type":"config-generated"}`)
	return generateResultJSON(generateResult{
		OK: true, ConfigJSON: configJSON,
		GeneratedCount: len(res.Generated),
		Skipped:        skipped, Warnings: res.Warnings,
	})
}

// adaptForIOS 把 singboxgen 的桌面形态配置改成 iOS PacketTunnel
// 形态：入站换成单个 TUN 入站。
//
// singboxgen 目前只生成 mixed 入站（127.0.0.1:18080，桌面系统代理
// 形态，TUN 入站不在其范围）；iOS 扩展里 mixed 入站没用（别的
// App 连不进来），libbox 需要 TUN 入站才会回调 PlatformInterface
// 的 OpenTun、由宿主 setTunnelNetworkSettings 建 utun。所以这里
// 替换 inbounds 段，其余（dns/outbounds/route/experimental）原样
// 透传——路由规则不引用 mixed-in（仅局域网共享 lan-in 被引用，
// iOS 共享二期、此处不开启），替换不破坏引用。
//
// TUN 字段按 sing-box 官方 TUN 入站文档（2026-12-17 核对
// https://sing-box.sagernet.org/en/docs/configuration/inbound/tun/ ）：
// address 为 TUN 接口 IPv4/IPv6 前缀，auto_route 让内核经
// OpenTun 给出默认路由。mtu 不写：NetworkExtension 下 libbox
// 自动选 4064（utun 头部预留）。stack 不写：用内核默认，
// 真机再按兼容性/内存调（mixed/system/gvisor 待压测）。
// 地址段 172.18.0.1/30 + fdfe:dcba:9876::1/126 为官方文档示例
// 形态的私有段，非真实服务器；与客户局域网撞段的概率低，
// 若真机发现冲突再改并做成设置项。
func adaptForIOS(config []byte) (string, string) {
	var sections struct {
		Log          json.RawMessage `json:"log,omitempty"`
		DNS          json.RawMessage `json:"dns"`
		Inbounds     json.RawMessage `json:"inbounds"`
		Outbounds    json.RawMessage `json:"outbounds"`
		Route        json.RawMessage `json:"route"`
		Experimental json.RawMessage `json:"experimental,omitempty"`
	}
	if err := json.Unmarshal(config, &sections); err != nil {
		return "", "生成的配置解析失败：" + err.Error()
	}
	sections.Inbounds = json.RawMessage(`[{
  "type": "tun",
  "tag": "tun-in",
  "address": [
    "172.18.0.1/30",
    "fdfe:dcba:9876::1/126"
  ],
  "auto_route": true,
  "strict_route": true
}]`)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(sections); err != nil {
		return "", "生成 iOS 配置失败：" + err.Error()
	}
	return buf.String(), ""
}
