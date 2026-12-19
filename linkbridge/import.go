package linkbridge

import (
	"context"
	"encoding/json"
	"strings"

	"linkgo/internal/configimport"
)

// 导入结果 JSON（ImportContent / ImportSubscription 返回）：
// {"ok":bool,"error":"中文原因","profileName":"...","source":"...",
//
//	"detectedFormat":"...","nodeCount":N,"skippedCount":M,
//	"warnings":["第 3 行跳过：…", …]}
//
// skippedCount = 解析时跳过的坏/不支持条目数，必须明示给客户，
// 不能静默丢节点（design.md §2.4）。
type importResult struct {
	OK             bool     `json:"ok"`
	Error          string   `json:"error,omitempty"`
	ProfileName    string   `json:"profileName,omitempty"`
	Source         string   `json:"source,omitempty"`
	DetectedFormat string   `json:"detectedFormat,omitempty"`
	NodeCount      int      `json:"nodeCount"`
	SkippedCount   int      `json:"skippedCount"`
	Warnings       []string `json:"warnings,omitempty"`
}

func resultJSON(r importResult) string {
	out, _ := json.Marshal(r)
	return string(out)
}

// ImportContent 解析客户粘贴/从文件读入的内容（Clash YAML、
// base64 节点列表、多行分享链接、单个分享链接，自动识别），
// 成功后保存为当前 Profile。name 可空。
// 软件不内置节点：content 全部来自客户自己导入。
func ImportContent(name string, content string) string {
	if errText := importGuard(); errText != "" {
		return resultJSON(importResult{OK: false, Error: errText})
	}
	profile, err := configimport.ParseContent(name, []byte(content))
	if err != nil {
		return resultJSON(importResult{OK: false, Error: err.Error()})
	}
	return adoptProfile(profile)
}

// ImportSubscription 抓取客户自己填写的订阅链接并解析保存。
// 阻塞调用（网络请求，默认超时见 configimport），Swift 侧放后台队列。
// 只访问客户填入的 URL，不访问任何内置地址。
func ImportSubscription(subscriptionURL string) string {
	// 先挡扩展进程再抓网络：扩展只读，且不应发起订阅请求。
	if errText := importGuard(); errText != "" {
		return resultJSON(importResult{OK: false, Error: errText})
	}
	profile, err := configimport.FetchSubscription(
		context.Background(), strings.TrimSpace(subscriptionURL))
	if err != nil {
		return resultJSON(importResult{OK: false, Error: err.Error()})
	}
	return adoptProfile(profile)
}

func adoptProfile(profile *configimport.Profile) string {
	g.mu.Lock()
	if g.dir == "" {
		g.mu.Unlock()
		return resultJSON(importResult{OK: false, Error: "还没初始化数据目录"})
	}
	if g.readOnly {
		g.mu.Unlock()
		return resultJSON(importResult{OK: false, Error: "扩展进程不能导入配置，请在主 App 操作"})
	}
	g.profile = profile
	g.skipped = len(profile.Warnings)
	// 选中节点若不在新 Profile 里就清空，避免生成配置时指向不存在的节点。
	if g.selectedNode != "" && !hasNode(profile, g.selectedNode) {
		g.selectedNode = ""
	}
	g.lastError = ""
	errText := g.saveLocked()
	g.mu.Unlock()
	if errText != "" {
		return resultJSON(importResult{OK: false, Error: errText})
	}
	g.emit(`{"type":"profile-imported"}`)
	return resultJSON(importResult{
		OK: true, ProfileName: profile.Name,
		Source: string(profile.Source), DetectedFormat: string(profile.DetectedFormat),
		NodeCount: len(profile.Nodes), SkippedCount: len(profile.Warnings),
		Warnings: profile.Warnings,
	})
}

func hasNode(p *configimport.Profile, name string) bool {
	for _, n := range p.Nodes {
		if n.Name == name {
			return true
		}
	}
	return false
}

// ClearProfile 删除已导入配置与已生成的 sing-box JSON，回到空状态。
// 返回空串 = 成功。
func ClearProfile() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.readOnly {
		return "扩展进程不能删除配置，请在主 App 操作"
	}
	g.profile = nil
	g.skipped = 0
	g.selectedNode = ""
	if g.dir != "" {
		removeQuiet(g.profilePath())
		removeQuiet(g.singBoxConfigPath())
	}
	return ""
}

// importGuard 在解析/抓取之前检查进程角色：未初始化或扩展只读
// 进程直接拒绝，不先解析内容（否则坏内容会先报解析错误、掩盖
// 只读原因；订阅抓取更不能在扩展里发起）。
func importGuard() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.dir == "" {
		return "还没初始化数据目录"
	}
	if g.readOnly {
		return "扩展进程不能导入配置，请在主 App 操作"
	}
	return ""
}
