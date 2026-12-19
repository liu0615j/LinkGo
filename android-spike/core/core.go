// Package linkgocore 是链行自有 Go 核心的 gomobile 入口。
// 只暴露简单类型（string/bool/error），复用 configimport 导入解析与
// singboxgen 配置生成；不内置任何节点，节点全部来自用户导入内容。
// 状态/日志里不回显订阅链接与节点密码。
package linkgocore

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"linkgo/internal/configimport"
	"linkgo/internal/singboxgen"
)

// Version 返回自有核心版本。
func Version() string { return "linkgo-core-0.1.19" }

// guard 把 Go panic 转成 error 返回界面，避免 panic 穿过 gomobile 杀进程。
func guard(err *error) {
	if r := recover(); r != nil {
		*err = fmt.Errorf("核心内部错误（已捕获）：%v", r)
	}
}

// nodeSummary 是给界面展示的单个节点（不含凭据）。
type nodeSummary struct {
	Name       string `json:"name"`
	Protocol   string `json:"protocol"`
	Server     string `json:"server"`
	Port       int    `json:"port"`
	Tag        string `json:"tag,omitempty"`
	Usable     bool   `json:"usable"`
	SkipReason string `json:"skipReason,omitempty"`
}

type profileSummary struct {
	Name         string        `json:"name"`
	Format       string        `json:"format"`
	NodeCount    int           `json:"nodeCount"`
	UsableCount  int           `json:"usableCount"`
	SkippedCount int           `json:"skippedCount"`
	Nodes        []nodeSummary `json:"nodes"`
	Warnings     []string      `json:"warnings"`
}

// ParseSummary 解析用户导入内容，只回节点数与协议分布，不回密码等凭据。
func ParseSummary(content string) (_ string, err error) {
	defer guard(&err)
	profile, err := configimport.ParseContent("导入的配置", []byte(content))
	if err != nil {
		return "", err
	}
	counts := map[string]int{}
	for _, n := range profile.Nodes {
		counts[n.Protocol]++
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s×%d", k, counts[k]))
	}
	return fmt.Sprintf("共 %d 个节点（%s），警告 %d 条", len(profile.Nodes), strings.Join(parts, "、"), len(profile.Warnings)), nil
}

// Summarize 解析导入内容并试生成配置，返回 JSON 摘要：节点列表
// （含可用/跳过与中文原因）、计数、警告。不含凭据与订阅链接。
func Summarize(content string) (_ string, err error) {
	defer guard(&err)
	profile, err := configimport.ParseContent("导入的配置", []byte(content))
	if err != nil {
		return "", err
	}
	return summarizeProfile(profile)
}

// SummarizeMulti 多条来源（订阅/手动导入各一条）合并摘要：
// contentsJSON 是 JSON 字符串数组，每条是一份导入原文。删除订阅
// 后界面传剩余条目即可。AAR 重打后界面改调本入口；重打前界面在
// Java 层合并单条摘要，结果一致。
func SummarizeMulti(contentsJSON string) (_ string, err error) {
	defer guard(&err)
	profile, err := parseMulti(contentsJSON)
	if err != nil {
		return "", err
	}
	return summarizeProfile(profile)
}

// parseMulti 解析多条导入原文并合并节点（顺序即条目顺序）。
func parseMulti(contentsJSON string) (*configimport.Profile, error) {
	var contents []string
	if err := json.Unmarshal([]byte(contentsJSON), &contents); err != nil {
		return nil, fmt.Errorf("导入内容格式不对")
	}
	var sources []configimport.StoredSource
	for i, content := range contents {
		profile, err := configimport.ParseContent("导入的配置", []byte(content))
		if err != nil {
			return nil, err
		}
		sources = append(sources, configimport.StoredSource{
			ID: fmt.Sprintf("src-%d", i), Profile: profile,
		})
	}
	merged := configimport.MergeSources(sources)
	if merged == nil {
		return nil, fmt.Errorf("还没有导入订阅或节点")
	}
	return merged, nil
}

func summarizeProfile(profile *configimport.Profile) (_ string, err error) {
	res, genErr := singboxgen.Generate(profile.Nodes, singboxgen.Options{
		Mode: singboxgen.ModeRule, DisableRuleSets: true,
	})
	// tag 按生成顺序与节点名对应；跳过原因按名字对应（重名取第一条）。
	tagByName := map[string]string{}
	for _, g := range res.Generated {
		if _, ok := tagByName[g.Name]; !ok {
			tagByName[g.Name] = g.Tag
		}
	}
	skipByName := map[string]string{}
	for _, s := range res.Skipped {
		if _, ok := skipByName[s.Name]; !ok {
			skipByName[s.Name] = s.Reason
		}
	}
	sum := profileSummary{
		Name:         profile.Name,
		Format:       string(profile.DetectedFormat),
		NodeCount:    len(profile.Nodes),
		UsableCount:  len(res.Generated),
		SkippedCount: len(res.Skipped),
		Warnings:     append([]string{}, profile.Warnings...),
	}
	sum.Warnings = append(sum.Warnings, res.Warnings...)
	usedTag := map[string]bool{}
	for _, n := range profile.Nodes {
		ns := nodeSummary{Name: n.Name, Protocol: n.Protocol, Server: n.Server, Port: n.Port}
		if reason, skipped := skipByName[n.Name]; skipped && tagByName[n.Name] == "" {
			ns.SkipReason = reason
		} else if tag := tagByName[n.Name]; tag != "" && !usedTag[tag] {
			ns.Tag = tag
			ns.Usable = true
			usedTag[tag] = true
		} else if reason, skipped := skipByName[n.Name]; skipped {
			ns.SkipReason = reason
		} else {
			// 重名节点的 tag 后缀对应不上时保守标可用但无 tag，
			// 界面选它时按自动处理；生成配置本身不受影响。
			ns.Usable = true
		}
		sum.Nodes = append(sum.Nodes, ns)
	}
	if genErr != nil {
		sum.Warnings = append(sum.Warnings, genErr.Error())
	}
	data, err := json.Marshal(sum)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// FetchContent 抓取用户填入的订阅链接，校验能解析后返回原文
// （界面保存原文，连接时再生成配置）。报错不回显完整链接。
func FetchContent(subscriptionURL string) (_ string, err error) {
	defer guard(&err)
	subscriptionURL = strings.TrimSpace(subscriptionURL)
	parsed, err := url.Parse(subscriptionURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", fmt.Errorf("订阅链接格式不对，应以 http:// 或 https:// 开头")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, subscriptionURL, nil)
	if err != nil {
		return "", fmt.Errorf("订阅链接格式不对")
	}
	req.Header.Set("User-Agent", configimport.DefaultUserAgent)
	req.Header.Set("Accept", "*/*")
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return "", fmt.Errorf("抓取订阅失败，请检查网络和链接（连接中抓取可能受当前代理影响，可先断开再导入）")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("订阅服务器返回了错误状态 %d，链接可能已过期或填错了", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, configimport.DefaultMaxSubscriptionBytes+1))
	if err != nil {
		return "", fmt.Errorf("读取订阅内容失败")
	}
	if int64(len(body)) > configimport.DefaultMaxSubscriptionBytes {
		return "", fmt.Errorf("订阅内容太大了，不像是正常的订阅")
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return "", fmt.Errorf("订阅服务器返回了空内容，链接可能已过期")
	}
	if _, err := configimport.ParseContent("订阅", body); err != nil {
		return "", fmt.Errorf("订阅内容解析失败：%v", err)
	}
	return string(body), nil
}

// GenerateAndroidConfig 旧签名兼容入口（已发布的合并 AAR 仍是这个
// 签名）：不传本地规则集路径，规则模式降级。0.1.28 起界面在 Java
// 层把 APK assets 里的 geosite-cn/geoip-cn .srs 释放到 filesDir 并
// 注入本地规则集真分流；AAR 重打后改调下面的新入口，结果一致。
func GenerateAndroidConfig(content, mode, selectedTag string, share bool, cachePath string) (string, error) {
	return generateAndroidConfig(content, mode, selectedTag, share, "", "")
}

// GenerateAndroidConfigWithRuleSets 生成安卓 libbox 配置，规则模式
// 用本地 geosite-cn/geoip-cn .srs 真分流：国内域名 DNS 走
// dns-direct（UDP 223.5.5.5 直连）、国内域名/IP 路由直连，其余
// DNS 经代理 TCP 8.8.8.8、流量走代理；私有网段直连。两个路径
// 必须同时给（APK assets 释放后的绝对路径），只给一个报错，
// 不静默降级冒充真分流。全局/直连模式不引用规则集。
func GenerateAndroidConfigWithRuleSets(content, mode, selectedTag string, share bool, geositeCNPath, geoipCNPath string) (string, error) {
	if (geositeCNPath == "") != (geoipCNPath == "") {
		return "", fmt.Errorf("本地规则集路径不完整，无法启用规则真分流")
	}
	return generateAndroidConfig(content, mode, selectedTag, share, geositeCNPath, geoipCNPath)
}

// GenerateAndroidConfigMulti 多条来源合并生成安卓配置（删除订阅
// 后传剩余条目）。contentsJSON 同 SummarizeMulti。AAR 重打后界面
// 改调本入口；重打前界面在 Java 层合并单条生成结果。
func GenerateAndroidConfigMulti(contentsJSON, mode, selectedTag string, share bool, geositeCNPath, geoipCNPath string) (_ string, err error) {
	defer guard(&err)
	if (geositeCNPath == "") != (geoipCNPath == "") {
		return "", fmt.Errorf("本地规则集路径不完整，无法启用规则真分流")
	}
	profile, err := parseMulti(contentsJSON)
	if err != nil {
		return "", err
	}
	return generateAndroidConfigProfile(profile, mode, selectedTag, share, geositeCNPath, geoipCNPath)
}

func generateAndroidConfig(content, mode, selectedTag string, share bool, geositeCNPath, geoipCNPath string) (_ string, err error) {
	defer guard(&err)
	profile, err := configimport.ParseContent("导入的配置", []byte(content))
	if err != nil {
		return "", err
	}
	return generateAndroidConfigProfile(profile, mode, selectedTag, share, geositeCNPath, geoipCNPath)
}

func generateAndroidConfigProfile(profile *configimport.Profile, mode, selectedTag string, share bool, geositeCNPath, geoipCNPath string) (_ string, err error) {
	defer guard(&err)
	// 安卓不启用 cache_file（0.1.26）：在安卓无用，且 selector
	// 启动先读 cache selected 忽略配置 default。
	opts := singboxgen.Options{
		Mode:            singboxgen.Mode(mode),
		LANShare:        share,
		DisableRuleSets: geositeCNPath == "" || geoipCNPath == "",
		GeositeCNPath:   geositeCNPath,
		GeoIPCNPath:     geoipCNPath,
		DirectDNS:       "udp://223.5.5.5",
		// ipv4_only：prefer_ipv4 挡不住 AAAA 应答，双栈 TUN 下
		// 应用拿到 AAAA 经不支持 IPv6 出口的节点黑洞。
		DNSStrategy: "ipv4_only",
		// dns-remote 改 TCP 8.8.8.8（0.1.27）：旧 DoH
		// https://1.1.1.1 经节点 TLS 握手被拒，所有新域名
		// 解析失败（真机 process DNS packet: tls handshake
		// failure）；TCP 去掉 TLS 单点，仍 detour proxy。
		RemoteDNS: "tcp://8.8.8.8",
	}
	if selectedTag != "" {
		opts.SelectedTag = selectedTag
	}
	res, err := singboxgen.Generate(profile.Nodes, opts)
	if err != nil {
		return "", err
	}
	var cfg map[string]any
	if err := json.Unmarshal(res.Config, &cfg); err != nil {
		return "", fmt.Errorf("生成配置失败：%v", err)
	}
	inbounds := []any{
		map[string]any{
			"type": "tun", "tag": "tun-in",
			"address":      []string{"172.19.0.1/30", "fdfe:dcba:9876::1/126"},
			"mtu":          9000,
			"auto_route":   true,
			"strict_route": true,
			"stack":        "gvisor",
		},
	}
	if old, ok := cfg["inbounds"].([]any); ok {
		for _, item := range old {
			if m, ok := item.(map[string]any); ok && m["tag"] == "lan-in" {
				inbounds = append(inbounds, m)
			}
		}
	}
	cfg["inbounds"] = inbounds
	if route, ok := cfg["route"].(map[string]any); ok {
		route["auto_detect_interface"] = true
		// 不写 default_network_strategy=fallback（0.1.26 去掉）：
		// 默认接口正确时它只剩 BindToInterface 竞速 EPERM 副作用。
		delete(route, "default_network_strategy")
		// 节点域名解析带超时，不无限等单点 DoH。
		route["default_domain_resolver"] = map[string]any{
			"server": "dns-direct", "timeout": "5s", "strategy": "ipv4_only",
		}
	}
	// DNS 去单点：dns-direct 由 DoH 改 UDP 223.5.5.5，dns-remote
	// 由 DoH 改 TCP 8.8.8.8（保留 detour proxy），整体超时。
	if dns, ok := cfg["dns"].(map[string]any); ok {
		dns["strategy"] = "ipv4_only"
		dns["timeout"] = "10s"
		if servers, ok := dns["servers"].([]any); ok {
			for _, item := range servers {
				if m, ok := item.(map[string]any); ok && m["tag"] == "dns-direct" {
					m["type"] = "udp"
					m["server"] = "223.5.5.5"
					delete(m, "path")
					delete(m, "detour")
					delete(m, "server_port")
				}
				if m, ok := item.(map[string]any); ok && m["tag"] == "dns-remote" {
					m["type"] = "tcp"
					m["server"] = "8.8.8.8"
					m["detour"] = "proxy"
					delete(m, "path")
					delete(m, "server_port")
				}
			}
		}
	}
	// 手动选节点不生成 urltest 组（旧版手动也测全部节点抢带宽）。
	if selectedTag != "" && selectedTag != "auto" {
		if outbounds, ok := cfg["outbounds"].([]any); ok {
			kept := []any{}
			for _, item := range outbounds {
				m, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if m["type"] == "urltest" {
					continue
				}
				if m["type"] == "selector" {
					if members, ok := m["outbounds"].([]any); ok {
						keptMembers := []any{}
						for _, member := range members {
							if member != "auto" {
								keptMembers = append(keptMembers, member)
							}
						}
						m["outbounds"] = keptMembers
					}
				}
				kept = append(kept, m)
			}
			cfg["outbounds"] = kept
		}
	}
	if exp, ok := cfg["experimental"].(map[string]any); ok {
		delete(exp, "cache_file")
		if len(exp) == 0 {
			delete(cfg, "experimental")
		}
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return "", fmt.Errorf("生成配置失败：%v", err)
	}
	return string(data), nil
}
