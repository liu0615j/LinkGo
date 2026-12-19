package configimport

import (
	"fmt"
	"regexp"
	"strings"
)

var clashProxiesRe = regexp.MustCompile(`(?m)^proxies\s*:`)

// ParseContent 自动识别导入内容格式并解析：
//
//   - Clash YAML（含顶层 proxies:）
//   - base64 节点列表（标准/urlsafe、有无填充、含换行都可以；
//     解码后是 URI 列表或 Clash YAML 都能识别）
//   - 多行 URI 列表
//   - 单个节点 URI
//
// name 为空时使用默认名称。个别坏节点会被跳过并记入 Profile.Warnings；
// 一个可用节点都没有时返回中文错误。
func ParseContent(name string, content []byte) (*Profile, error) {
	original := strings.TrimPrefix(string(content), "\ufeff")
	text := strings.TrimSpace(original)
	if text == "" {
		return nil, fmt.Errorf("导入内容是空的")
	}
	if strings.TrimSpace(name) == "" {
		name = "导入的配置"
	}

	// 1) Clash YAML（传原文，保证透传保存一字不改）。
	if clashProxiesRe.MatchString(text) {
		return ParseClashYAML(name, []byte(original))
	}

	// 2) URI 列表 / 单个 URI（首个有效行带协议头）。
	lines := candidateLines(text)
	if len(lines) > 0 && strings.Contains(lines[0], "://") {
		return parseURIList(name, lines)
	}

	// 3) base64 节点列表。
	if decoded, err := decodeBase64Loose(text); err == nil {
		decodedText := strings.TrimSpace(string(decoded))
		if clashProxiesRe.MatchString(decodedText) {
			profile, err := ParseClashYAML(name, []byte(decodedText))
			if err != nil {
				return nil, err
			}
			profile.Source = SourceBase64List
			profile.DetectedFormat = SourceClashYAML
			return profile, nil
		}
		decodedLines := candidateLines(decodedText)
		if len(decodedLines) > 0 && strings.Contains(decodedLines[0], "://") {
			profile, err := parseURIList(name, decodedLines)
			if err != nil {
				return nil, err
			}
			profile.Source = SourceBase64List
			profile.DetectedFormat = SourceBase64List
			return profile, nil
		}
	}

	return nil, fmt.Errorf("无法识别这份内容。支持的格式：Clash YAML 配置、base64 节点列表、多行节点链接（每行一个）、单个节点链接（ss://、vmess://、vless://、trojan://、hysteria://、hysteria2://、tuic://、anytls://、socks5://、http://）")
}

// candidateLines 取非空、非注释行。
func candidateLines(text string) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		lines = append(lines, line)
	}
	return lines
}

func parseURIList(name string, lines []string) (*Profile, error) {
	var nodes []Node
	var warnings []string
	var firstErr error
	for i, line := range lines {
		node, err := ParseURI(line)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			warnings = append(warnings, fmt.Sprintf("第 %d 行跳过：%v", i+1, err))
			continue
		}
		nodes = append(nodes, node)
	}
	if len(nodes) == 0 {
		if len(lines) == 1 && firstErr != nil {
			return nil, firstErr
		}
		return nil, fmt.Errorf("没有解析出任何可用节点：%v", firstErr)
	}
	source := SourceURIList
	if len(lines) == 1 {
		source = SourceSingleURI
	}
	return &Profile{
		Name:           name,
		Source:         source,
		DetectedFormat: source,
		Nodes:          nodes,
		Warnings:       warnings,
	}, nil
}
