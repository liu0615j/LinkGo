package linkbridge

import (
	"encoding/json"
	"os"

	"linkgo/internal/configimport"
)

// StatusJSON 返回当前状态（主 App 界面与扩展共用同一形态，
// 与面板 API 契约同名同义，design.md §3）：
// {"configured":bool,"readOnly":bool,"hasProfile":bool,
//
//	"profileName":"...","source":"...","nodeCount":N,"skippedCount":M,
//	"mode":"rule|global|direct","selectedNode":"...",
//	"hasSingBoxConfig":bool,"generatorReady":bool,"lastError":"..."}
func StatusJSON() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := map[string]any{
		"configured":           g.dir != "",
		"readOnly":             g.readOnly,
		"hasProfile":           g.profile != nil,
		"mode":                 g.mode,
		"selectedNode":         g.selectedNode,
		"skippedCount":         g.skipped,
		"generatorReady":       true, // singboxgen 已直连，不再有待接状态
		"hasSingBoxConfig":     false,
		"generatedNodeCount":   g.generatedCount,
		"generateSkippedCount": len(g.generateSkipped),
		"lastError":            g.lastError,
	}
	sources := []map[string]any{}
	for _, src := range g.sources {
		if src.Profile == nil {
			continue
		}
		item := map[string]any{
			"id": src.ID, "kind": configimport.SourceKind(src.Profile),
			"label":     configimport.SourceLabel(src.Profile),
			"nodeCount": len(src.Profile.Nodes),
		}
		if sub := src.Profile.Subscription; sub != nil {
			item["upload"], item["download"] = sub.Upload, sub.Download
			item["total"], item["expire"] = sub.Total, sub.Expire
		}
		sources = append(sources, item)
	}
	st["sources"] = sources
	if g.profile != nil {
		st["profileName"] = g.profile.Name
		st["source"] = string(g.profile.Source)
		st["nodeCount"] = len(g.profile.Nodes)
	} else {
		st["profileName"] = ""
		st["source"] = ""
		st["nodeCount"] = 0
	}
	if g.dir != "" {
		if _, err := os.Stat(g.singBoxConfigPath()); err == nil {
			st["hasSingBoxConfig"] = true
		}
	}
	out, _ := json.Marshal(st)
	return string(out)
}

// ListNodesJSON 返回节点列表（只含展示字段，不含凭据参数）：
// {"ok":bool,"error":"...","nodes":[{"name","protocol","server","port"}]}
// 空状态（未导入）返回 ok=true、nodes=[]，界面据此显示导入引导。
func ListNodesJSON() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	type nodeView struct {
		Name     string `json:"name"`
		Protocol string `json:"protocol"`
		Server   string `json:"server"`
		Port     int    `json:"port"`
		SourceID string `json:"sourceId"`
	}
	nodes := []nodeView{}
	for _, src := range g.sources {
		if src.Profile == nil {
			continue
		}
		for _, n := range src.Profile.Nodes {
			nodes = append(nodes, nodeView{n.Name, n.Protocol, n.Server, n.Port, src.ID})
		}
	}
	out, _ := json.Marshal(map[string]any{"ok": true, "nodes": nodes})
	return string(out)
}

// SetMode 设置分流模式：rule（规则）/ global（全局）/ direct（直连）。
// 返回空串 = 成功。模式变更后需重新 GenerateSingBoxJSON 才生效。
func SetMode(mode string) string {
	switch mode {
	case "rule", "global", "direct":
	default:
		return "模式不对，应为 rule / global / direct"
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.mode = mode
	return g.saveLocked()
}

// SelectNode 选中节点（空串 = 自动选择）。返回空串 = 成功。
func SelectNode(name string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if name != "" {
		if g.profile == nil {
			return "还没导入节点"
		}
		if !hasNode(g.profile, name) {
			return "没有这个节点：" + name
		}
	}
	g.selectedNode = name
	return g.saveLocked()
}

func removeQuiet(path string) { _ = os.Remove(path) }
