package configimport

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	clashProxiesRe = regexp.MustCompile(`(?m)^proxies\s*:`)
	nodeURIRe      = regexp.MustCompile(`(?i)\b(?:ss|vmess|vless|trojan|hysteria2|hy2|hysteria|tuic|anytls|socks5|socks|https?)://[^\s<>"']+`)
	base64LineRe   = regexp.MustCompile(`^[A-Za-z0-9+/=_-]+$`)
)

// ParseContent 自动识别导入内容格式并解析：
//
//   - Clash YAML（含顶层 proxies:）
//   - sing-box / SIP008 / Xray 等 JSON
//   - base64 节点列表（标准/urlsafe、有无填充、含换行都可以；
//     解码后是 URI 列表、Clash YAML 或 JSON 都能识别）
//   - 多行 URI 列表（状态行、说明行混在节点前后也能提取）
//   - Surge / Loon / Quantumult X 风格的 key=value 节点列表
//   - 单个节点 URI
//
// name 为空时使用默认名称。个别坏节点会被跳过并记入 Profile.Warnings；
// 一个可用节点都没有时返回中文错误。错误只说内容的大致类型和大小，
// 不回显订阅内容、节点密码或链接。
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

	// 2) JSON（sing-box、SIP008、Xray、节点数组等）。
	if strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") {
		if profile, err := parseJSONContent(name, []byte(text)); err == nil {
			return profile, nil
		}
	}

	// 3) URI 列表 / 单个 URI。现成订阅项目常在节点前后加流量、
	// 到期或说明行，不能要求第一行就是节点链接。
	if lines := extractNodeURIs(text); len(lines) > 0 {
		if profile, err := parseURIList(name, lines); err == nil {
			profile.Warnings = append(profile.Warnings, ignoredLineWarnings(text)...)
			return profile, nil
		}
	}

	// 4) base64 节点列表。先试整份内容，再试只拼看起来像 base64
	// 的行，兼容状态行和 base64 正文混在一起的返回。
	for _, candidate := range base64Candidates(text) {
		decoded, err := decodeBase64Loose(candidate)
		if err != nil {
			continue
		}
		decodedText := strings.TrimSpace(strings.TrimPrefix(string(decoded), "\ufeff"))
		if decodedText == "" || !utf8.ValidString(decodedText) {
			continue
		}
		if clashProxiesRe.MatchString(decodedText) {
			profile, err := ParseClashYAML(name, []byte(decodedText))
			if err != nil {
				continue
			}
			profile.Source = SourceBase64List
			profile.DetectedFormat = SourceClashYAML
			return profile, nil
		}
		if strings.HasPrefix(decodedText, "{") || strings.HasPrefix(decodedText, "[") {
			if profile, err := parseJSONContent(name, []byte(decodedText)); err == nil {
				profile.Source = SourceBase64List
				return profile, nil
			}
		}
		if lines := extractNodeURIs(decodedText); len(lines) > 0 {
			profile, err := parseURIList(name, lines)
			if err != nil {
				continue
			}
			profile.Source = SourceBase64List
			profile.DetectedFormat = SourceBase64List
			profile.Warnings = append(profile.Warnings, ignoredLineWarnings(decodedText)...)
			return profile, nil
		}
		if profile, err := parseKeyValueList(name, decodedText); err == nil {
			profile.Source = SourceBase64List
			return profile, nil
		}
	}

	// 5) Surge / Loon / Quantumult X 风格节点列表。
	if profile, err := parseKeyValueList(name, text); err == nil {
		return profile, nil
	}

	return nil, fmt.Errorf("无法识别这份内容（看起来像%s，约 %s）。请确认复制的是订阅链接，不是面板或登录页链接",
		describeContent(text), humanBytes(len(content)))
}

// extractNodeURIs 从整份文本里提取支持的节点 URI。
// http/https 只有带端口时才算 HTTP 代理节点，避免把订阅链接、
// 说明里的网址误认成节点。
func extractNodeURIs(text string) []string {
	text = html.UnescapeString(text)
	matches := nodeURIRe.FindAllString(text, -1)
	var lines []string
	for _, match := range matches {
		line := strings.TrimRight(strings.TrimSpace(match), ".,;)]}")
		scheme, _, _ := strings.Cut(line, "://")
		scheme = strings.ToLower(scheme)
		if scheme == "http" || scheme == "https" {
			parsed, err := url.Parse(line)
			if err != nil || parsed.Port() == "" {
				continue
			}
		}
		lines = append(lines, line)
	}
	return lines
}

// ignoredLineWarnings 给明显不是节点、也不是订阅状态说明的行留警告。
// 状态行（流量、到期、更新时间等）是现成订阅项目的正常返回，不警告。
func ignoredLineWarnings(text string) []string {
	var warnings []string
	for i, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || nodeURIRe.MatchString(line) {
			continue
		}
		lower := strings.ToLower(line)
		statusLike := strings.Contains(line, "：") || strings.Contains(line, ":") ||
			strings.Contains(line, "流量") || strings.Contains(line, "到期") ||
			strings.Contains(line, "更新") || strings.Contains(line, "说明") ||
			strings.Contains(lower, "subscription") || strings.Contains(lower, "upload") ||
			strings.Contains(lower, "download") || strings.Contains(lower, "expire")
		if statusLike {
			continue
		}
		warnings = append(warnings, fmt.Sprintf("第 %d 行不是节点链接，已跳过", i+1))
		if len(warnings) >= 5 {
			break
		}
	}
	return warnings
}

func base64Candidates(text string) []string {
	candidates := []string{text}
	var chunks []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if len(line) >= 20 && base64LineRe.MatchString(line) {
			chunks = append(chunks, line)
		}
	}
	if len(chunks) > 0 {
		joined := strings.Join(chunks, "")
		if joined != strings.Join(strings.Fields(text), "") {
			candidates = append(candidates, joined)
		}
	}
	return candidates
}

// parseKeyValueList 解析 Surge / Loon / Quantumult X 常见的
// key=value 节点行。只处理能明确识别协议、服务器和端口的行。
func parseKeyValueList(name, text string) (*Profile, error) {
	var nodes []Node
	var warnings []string
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "[") {
			continue
		}
		node, ok := parseKeyValueNode(line)
		if !ok {
			continue
		}
		nodes = append(nodes, node)
	}
	if len(nodes) == 0 {
		return nil, fmt.Errorf("没有 key=value 节点")
	}
	return &Profile{
		Name:           name,
		Source:         SourceKeyValueList,
		DetectedFormat: SourceKeyValueList,
		Nodes:          nodes,
		Warnings:       warnings,
	}, nil
}

func parseKeyValueNode(line string) (Node, bool) {
	// Surge / Loon: 名称 = vmess, server, 443, username=..., tls=true
	if namePart, rest, ok := strings.Cut(line, "="); ok {
		fields := splitCommaFields(rest)
		if len(fields) >= 3 {
			protocol := normalizeJSONProtocol(fields[0])
			if isKeyValueProtocol(protocol) {
				if port, err := strconv.Atoi(strings.TrimSpace(fields[2])); err == nil {
					node := Node{
						Name:     strings.TrimSpace(namePart),
						Protocol: protocol,
						Server:   strings.TrimSpace(fields[1]),
						Port:     port,
						Params:   map[string]string{},
					}
					applyKeyValueParams(&node, fields[3:])
					if node.Server != "" && port >= 1 && port <= 65535 {
						if node.Name == "" {
							node.Name = defaultNodeName(protocol, node.Server, port)
						}
						return node, true
					}
				}
			}
		}
	}

	// Quantumult X: vmess=server:443, method=..., password=..., tag=名称
	fields := splitCommaFields(line)
	if len(fields) == 0 {
		return Node{}, false
	}
	protocolPart, hostPort, ok := strings.Cut(fields[0], "=")
	if !ok {
		return Node{}, false
	}
	protocol := normalizeJSONProtocol(protocolPart)
	if !isKeyValueProtocol(protocol) {
		return Node{}, false
	}
	server, port, err := splitHostPort(strings.TrimSpace(hostPort))
	if err != nil {
		return Node{}, false
	}
	node := Node{
		Protocol: protocol,
		Server:   server,
		Port:     port,
		Params:   map[string]string{},
	}
	applyKeyValueParams(&node, fields[1:])
	if node.Name == "" {
		node.Name = defaultNodeName(protocol, server, port)
	}
	return node, true
}

func isKeyValueProtocol(protocol string) bool {
	switch protocol {
	case "ss", "vmess", "vless", "trojan", "hysteria", "hysteria2", "tuic", "anytls", "socks5", "http", "https":
		return true
	default:
		return false
	}
}

func splitCommaFields(text string) []string {
	var fields []string
	var current strings.Builder
	quote := rune(0)
	for _, r := range text {
		switch {
		case quote != 0:
			current.WriteRune(r)
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
			current.WriteRune(r)
		case r == ',':
			fields = append(fields, strings.TrimSpace(current.String()))
			current.Reset()
		default:
			current.WriteRune(r)
		}
	}
	if strings.TrimSpace(current.String()) != "" {
		fields = append(fields, strings.TrimSpace(current.String()))
	}
	return fields
}

func applyKeyValueParams(node *Node, fields []string) {
	raw := map[string]string{}
	for _, field := range fields {
		key, value, ok := strings.Cut(field, "=")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.Trim(strings.TrimSpace(value), "\"'")
		raw[key] = value
	}
	if tag := raw["tag"]; tag != "" {
		node.Name = tag
	}
	if node.Protocol == "vmess" || node.Protocol == "vless" || node.Protocol == "tuic" {
		setParam(node.Params, "uuid", firstNonEmpty(raw["username"], raw["uuid"], raw["id"], raw["password"]))
	}
	setParam(node.Params, "password", raw["password"])
	setParam(node.Params, "username", raw["username"])
	setParam(node.Params, "method", firstNonEmpty(raw["method"], raw["encrypt-method"], raw["cipher"]))
	setParam(node.Params, "flow", raw["flow"])
	setParam(node.Params, "sni", firstNonEmpty(raw["sni"], raw["servername"], raw["server-name"], raw["peer"], raw["obfs-host"]))
	setParam(node.Params, "host", firstNonEmpty(raw["host"], raw["obfs-host"]))
	setParam(node.Params, "path", firstNonEmpty(raw["path"], raw["ws-path"], raw["obfs-uri"]))
	setParam(node.Params, "serviceName", firstNonEmpty(raw["grpc-service-name"], raw["service-name"]))
	setParam(node.Params, "alpn", raw["alpn"])
	setParam(node.Params, "fp", firstNonEmpty(raw["fp"], raw["fingerprint"], raw["client-fingerprint"]))
	setParam(node.Params, "pbk", firstNonEmpty(raw["pbk"], raw["public-key"]))
	setParam(node.Params, "sid", firstNonEmpty(raw["sid"], raw["short-id"]))
	setParam(node.Params, "obfs", raw["obfs"])
	setParam(node.Params, "obfs-password", firstNonEmpty(raw["obfs-password"], raw["obfs_password"]))
	if node.Protocol == "ss" {
		switch strings.ToLower(raw["obfs"]) {
		case "http", "tls":
			node.Params["plugin"] = "obfs-local"
			opts := "obfs=" + strings.ToLower(raw["obfs"])
			if host := firstNonEmpty(raw["obfs-host"], raw["host"]); host != "" {
				opts += ";obfs-host=" + host
			}
			node.Params["plugin_opts"] = opts
		}
	}

	if truthy(raw["tls"]) || strings.Contains(strings.ToLower(raw["obfs"]), "tls") || strings.HasSuffix(strings.ToLower(raw["obfs"]), "wss") {
		node.Params["tls"] = "true"
		if node.Protocol == "vless" {
			node.Params["security"] = "tls"
		}
	}
	if security := strings.ToLower(raw["security"]); security != "" {
		if node.Protocol == "vmess" {
			node.Params["cipher"] = security
		} else {
			node.Params["security"] = security
			if security == "tls" || security == "reality" {
				node.Params["tls"] = "true"
			}
		}
	}
	if truthy(raw["skip-cert-verify"]) || truthy(raw["insecure"]) || truthy(raw["allowinsecure"]) {
		node.Params["insecure"] = "true"
	}
	if truthy(raw["ws"]) || strings.Contains(strings.ToLower(raw["obfs"]), "ws") {
		node.Params["network"] = "ws"
	}
	if network := strings.ToLower(firstNonEmpty(raw["network"], raw["transport"], raw["type"])); network != "" {
		node.Params["network"] = network
	}
	if headers := raw["ws-headers"]; headers != "" {
		clean := map[string]string{}
		for _, part := range strings.Split(headers, "|") {
			key, value, ok := strings.Cut(part, ":")
			if ok && strings.TrimSpace(value) != "" {
				clean[strings.TrimSpace(key)] = strings.TrimSpace(value)
			}
		}
		if len(clean) > 0 {
			// 与 Clash 导入保持同一内部表示：headers 是 JSON 对象串。
			parts := make([]string, 0, len(clean))
			for key, value := range clean {
				parts = append(parts, strconv.Quote(key)+":"+strconv.Quote(value))
			}
			node.Params["headers"] = "{" + strings.Join(parts, ",") + "}"
			setParam(node.Params, "host", clean["Host"])
		}
	}
}

func truthy(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func describeContent(text string) string {
	lower := strings.ToLower(strings.TrimSpace(text))
	switch {
	case strings.HasPrefix(lower, "<!doctype html"), strings.HasPrefix(lower, "<html"), strings.Contains(lower, "<body"):
		return "网页"
	case strings.HasPrefix(lower, "{"), strings.HasPrefix(lower, "["):
		return "JSON"
	case strings.Contains(lower, "proxies:"), strings.Contains(lower, "proxy-groups:"):
		return "YAML 配置"
	case base64LineRe.MatchString(strings.Join(strings.Fields(lower), "")):
		return "base64 文本"
	default:
		return "纯文本"
	}
}

func humanBytes(size int) string {
	if size < 1024 {
		return fmt.Sprintf("%d 字节", size)
	}
	return fmt.Sprintf("%.1f KB", float64(size)/1024)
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
