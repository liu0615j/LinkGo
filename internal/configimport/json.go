package configimport

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// parseJSONContent 解析 JSON 订阅：sing-box 配置、SIP008、
// Xray outbounds、JSON 节点数组，以及把节点链接放在数组/字段里的
// 常见包装格式。只提取节点本身，不保存整份配置，避免把无关的
// 入站、路由或面板字段带进链行。
func parseJSONContent(name string, content []byte) (*Profile, error) {
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.UseNumber()
	var root any
	if err := decoder.Decode(&root); err != nil {
		return nil, err
	}

	var nodes []Node
	var warnings []string
	format := SourceJSONList
	collectJSONNodes(root, &nodes, &warnings, &format, 0)
	if len(nodes) == 0 {
		return nil, fmt.Errorf("JSON 里没有可用节点")
	}
	return &Profile{
		Name:           name,
		Source:         format,
		DetectedFormat: format,
		Nodes:          nodes,
		Warnings:       warnings,
	}, nil
}

func collectJSONNodes(value any, nodes *[]Node, warnings *[]string, format *SourceType, depth int) {
	if depth > 8 || value == nil {
		return
	}
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			collectJSONNodes(item, nodes, warnings, format, depth+1)
		}
	case string:
		text := strings.TrimSpace(v)
		if text == "" {
			return
		}
		if profile, err := ParseContent("导入的配置", []byte(text)); err == nil {
			*nodes = append(*nodes, profile.Nodes...)
			*warnings = append(*warnings, profile.Warnings...)
		}
	case map[string]any:
		if rawOutbounds, ok := v["outbounds"]; ok {
			if list, ok := rawOutbounds.([]any); ok && len(list) > 0 {
				// sing-box 与 Xray 都用 outbounds；字段形态不同，
				// nodeFromJSONObject 会分别识别。
				if first, ok := list[0].(map[string]any); ok {
					if _, hasSettings := first["settings"]; !hasSettings {
						*format = SourceSingBoxJSON
					}
				}
				for _, item := range list {
					collectJSONNodes(item, nodes, warnings, format, depth+1)
				}
				return
			}
		}
		for _, key := range []string{"servers", "proxies", "nodes", "items", "data", "result", "list"} {
			if child, ok := v[key]; ok {
				before := len(*nodes)
				collectJSONNodes(child, nodes, warnings, format, depth+1)
				if len(*nodes) > before {
					return
				}
			}
		}
		if node, warning, ok := nodeFromJSONObject(v); ok {
			*nodes = append(*nodes, node)
			if warning != "" {
				*warnings = append(*warnings, warning)
			}
			return
		}
		// 包装对象里可能还有嵌套的节点数组；只向下找一层层容器，
		// 不把任意字符串字段都当节点，避免误认说明文字。
		for _, child := range v {
			switch child.(type) {
			case []any, map[string]any:
				collectJSONNodes(child, nodes, warnings, format, depth+1)
			}
		}
	}
}

func nodeFromJSONObject(obj map[string]any) (Node, string, bool) {
	protocol := normalizeJSONProtocol(firstJSONString(obj, "type", "protocol", "proxy_type", "proxyType"))
	if protocol == "" {
		// SIP008 的 server 对象没有 type，靠 method/password 识别。
		if firstJSONString(obj, "method") != "" && firstJSONString(obj, "server", "address") != "" {
			protocol = "ss"
		} else {
			return Node{}, "", false
		}
	}
	switch protocol {
	case "selector", "urltest", "direct", "block", "dns", "freedom", "blackhole":
		return Node{}, "", false
	}

	params := map[string]string{}
	server := firstJSONString(obj, "server", "address", "add", "host")
	port := firstJSONInt(obj, "server_port", "serverPort", "port")
	name := firstJSONString(obj, "tag", "name", "remarks", "remark", "ps")

	// Xray outbound：节点在 settings.vnext / settings.servers，
	// 传输与 TLS 在 streamSettings。
	if settings, ok := obj["settings"].(map[string]any); ok {
		applyXraySettings(settings, &server, &port, params)
		if stream, ok := obj["streamSettings"].(map[string]any); ok {
			applyXrayStreamSettings(stream, params)
		}
	}

	setParam(params, "uuid", firstJSONString(obj, "uuid", "id"))
	setParam(params, "password", firstJSONString(obj, "password", "auth"))
	setParam(params, "username", firstJSONString(obj, "username", "user"))
	setParam(params, "method", firstJSONString(obj, "method", "cipher"))
	setParam(params, "flow", firstJSONString(obj, "flow"))
	setParam(params, "plugin", firstJSONString(obj, "plugin"))
	setParam(params, "plugin_opts", firstJSONString(obj, "plugin_opts", "plugin-opts", "pluginOpts"))
	setParam(params, "congestion_control", firstJSONString(obj, "congestion_control", "congestion-controller"))
	setParam(params, "udp_relay_mode", firstJSONString(obj, "udp_relay_mode", "udp-relay-mode"))
	setParam(params, "heartbeat", firstJSONString(obj, "heartbeat"))
	setParam(params, "hop_interval", firstJSONString(obj, "hop_interval", "hop-interval"))
	if v, ok := obj["zero_rtt_handshake"]; ok {
		setParam(params, "zero_rtt_handshake", jsonScalarString(v))
	}
	if v := firstJSONInt(obj, "alter_id", "alterId", "aid"); v > 0 {
		params["alterId"] = strconv.Itoa(v)
	}
	if v := firstJSONInt(obj, "up_mbps", "upMbps"); v > 0 {
		params["up"] = strconv.Itoa(v)
	}
	if v := firstJSONInt(obj, "down_mbps", "downMbps"); v > 0 {
		params["down"] = strconv.Itoa(v)
	}
	if ports := jsonStringList(obj["server_ports"]); len(ports) > 0 {
		params["server_ports"] = strings.Join(ports, ",")
		if port == 0 {
			// sing-box 端口跳跃可以没有单端口；内部模型需要一个
			// 占位端口展示，生成时 server_ports 会覆盖它。
			port = firstPortFromRanges(ports)
		}
	}

	// security 在 vmess 里是加密方式，在 vless 里是 tls/reality/none。
	security := strings.ToLower(firstJSONString(obj, "security"))
	if protocol == "vmess" {
		if security != "" {
			params["cipher"] = security
		}
	} else if security != "" {
		params["security"] = security
	}
	if network := firstJSONString(obj, "network"); network != "" {
		params["network"] = network
	}

	if tlsObj, ok := obj["tls"].(map[string]any); ok {
		applyJSONTLS(tlsObj, protocol, params)
	} else if enabled, ok := obj["tls"].(bool); ok && enabled {
		params["tls"] = "true"
		if protocol == "vless" && params["security"] == "" {
			params["security"] = "tls"
		}
	}
	setParam(params, "sni", firstJSONString(obj, "sni", "server_name", "serverName", "servername"))
	if insecure, ok := obj["insecure"].(bool); ok && insecure {
		params["insecure"] = "true"
	}
	if alpn := jsonStringList(obj["alpn"]); len(alpn) > 0 {
		params["alpn"] = strings.Join(alpn, ",")
	}

	if transportObj, ok := obj["transport"].(map[string]any); ok {
		applyJSONTransport(transportObj, params)
	}

	switch obfs := obj["obfs"].(type) {
	case map[string]any:
		setParam(params, "obfs", firstJSONString(obfs, "type"))
		setParam(params, "obfs-password", firstJSONString(obfs, "password"))
	case string:
		setParam(params, "obfs", obfs)
	}
	setParam(params, "obfs-password", firstJSONString(obj, "obfs-password", "obfs_password", "obfsPassword"))

	if server == "" || port < 1 || port > 65535 {
		return Node{}, fmt.Sprintf("跳过一个缺少服务器或端口的 %s JSON 节点", protocol), false
	}
	if name == "" {
		name = defaultNodeName(protocol, server, port)
	}
	return Node{
		Name:     name,
		Protocol: protocol,
		Server:   server,
		Port:     port,
		Params:   params,
	}, "", true
}

func applyJSONTLS(tlsObj map[string]any, protocol string, params map[string]string) {
	enabled, hasEnabled := tlsObj["enabled"].(bool)
	if hasEnabled && !enabled {
		return
	}
	params["tls"] = "true"
	if protocol == "vless" && params["security"] == "" {
		params["security"] = "tls"
	}
	setParam(params, "sni", firstJSONString(tlsObj, "server_name", "serverName", "sni"))
	if insecure, ok := tlsObj["insecure"].(bool); ok && insecure {
		params["insecure"] = "true"
	}
	if alpn := jsonStringList(tlsObj["alpn"]); len(alpn) > 0 {
		params["alpn"] = strings.Join(alpn, ",")
	}
	if utls, ok := tlsObj["utls"].(map[string]any); ok {
		setParam(params, "fp", firstJSONString(utls, "fingerprint"))
	}
	if reality, ok := tlsObj["reality"].(map[string]any); ok {
		if enabled, ok := reality["enabled"].(bool); !ok || enabled {
			params["security"] = "reality"
			setParam(params, "pbk", firstJSONString(reality, "public_key", "publicKey"))
			setParam(params, "sid", firstJSONString(reality, "short_id", "shortId"))
		}
	}
}

func applyJSONTransport(transportObj map[string]any, params map[string]string) {
	setParam(params, "network", firstJSONString(transportObj, "type"))
	setParam(params, "path", firstJSONString(transportObj, "path"))
	switch host := transportObj["host"].(type) {
	case string:
		setParam(params, "host", host)
	case []any:
		if hosts := jsonStringList(host); len(hosts) > 0 {
			params["host"] = strings.Join(hosts, ",")
		}
	}
	if headers, ok := transportObj["headers"].(map[string]any); ok {
		clean := map[string]string{}
		for key, value := range headers {
			if text := jsonScalarString(value); text != "" {
				clean[key] = text
			}
		}
		if len(clean) > 0 {
			if encoded, err := json.Marshal(clean); err == nil {
				params["headers"] = string(encoded)
			}
			setParam(params, "host", clean["Host"])
		}
	}
	setParam(params, "serviceName", firstJSONString(transportObj, "service_name", "serviceName"))
	if v := firstJSONInt(transportObj, "max_early_data", "maxEarlyData"); v > 0 {
		params["max-early-data"] = strconv.Itoa(v)
	}
	setParam(params, "early-data-header-name", firstJSONString(transportObj, "early_data_header_name", "earlyDataHeaderName"))
}

func applyXraySettings(settings map[string]any, server *string, port *int, params map[string]string) {
	if vnext, ok := settings["vnext"].([]any); ok && len(vnext) > 0 {
		if first, ok := vnext[0].(map[string]any); ok {
			if *server == "" {
				*server = firstJSONString(first, "address", "server")
			}
			if *port == 0 {
				*port = firstJSONInt(first, "port", "server_port")
			}
			if users, ok := first["users"].([]any); ok && len(users) > 0 {
				if user, ok := users[0].(map[string]any); ok {
					setParam(params, "uuid", firstJSONString(user, "id", "uuid"))
					setParam(params, "flow", firstJSONString(user, "flow"))
					setParam(params, "cipher", firstJSONString(user, "security"))
					if v := firstJSONInt(user, "alterId", "alter_id"); v > 0 {
						params["alterId"] = strconv.Itoa(v)
					}
				}
			}
		}
	}
	if servers, ok := settings["servers"].([]any); ok && len(servers) > 0 {
		if first, ok := servers[0].(map[string]any); ok {
			if *server == "" {
				*server = firstJSONString(first, "address", "server")
			}
			if *port == 0 {
				*port = firstJSONInt(first, "port", "server_port")
			}
			setParam(params, "password", firstJSONString(first, "password"))
			setParam(params, "method", firstJSONString(first, "method", "cipher"))
			setParam(params, "username", firstJSONString(first, "user", "username"))
			if users, ok := first["users"].([]any); ok && len(users) > 0 {
				if user, ok := users[0].(map[string]any); ok {
					setParam(params, "username", firstJSONString(user, "user", "username"))
					setParam(params, "password", firstJSONString(user, "pass", "password"))
				}
			}
		}
	}
	setParam(params, "password", firstJSONString(settings, "password"))
	setParam(params, "method", firstJSONString(settings, "method", "cipher"))
}

func applyXrayStreamSettings(stream map[string]any, params map[string]string) {
	setParam(params, "network", firstJSONString(stream, "network"))
	security := strings.ToLower(firstJSONString(stream, "security"))
	if security != "" && security != "none" {
		params["security"] = security
		params["tls"] = "true"
	}
	for _, key := range []string{"tlsSettings", "realitySettings"} {
		settings, ok := stream[key].(map[string]any)
		if !ok {
			continue
		}
		setParam(params, "sni", firstJSONString(settings, "serverName", "server_name", "sni"))
		if insecure, ok := settings["allowInsecure"].(bool); ok && insecure {
			params["insecure"] = "true"
		}
		if alpn := jsonStringList(settings["alpn"]); len(alpn) > 0 {
			params["alpn"] = strings.Join(alpn, ",")
		}
		setParam(params, "fp", firstJSONString(settings, "fingerprint"))
		setParam(params, "pbk", firstJSONString(settings, "publicKey", "public_key"))
		setParam(params, "sid", firstJSONString(settings, "shortId", "short_id"))
	}
	if ws, ok := stream["wsSettings"].(map[string]any); ok {
		params["network"] = "ws"
		setParam(params, "path", firstJSONString(ws, "path"))
		if headers, ok := ws["headers"].(map[string]any); ok {
			clean := map[string]string{}
			for key, value := range headers {
				if text := jsonScalarString(value); text != "" {
					clean[key] = text
				}
			}
			if len(clean) > 0 {
				if encoded, err := json.Marshal(clean); err == nil {
					params["headers"] = string(encoded)
				}
				setParam(params, "host", clean["Host"])
			}
		}
	}
	if grpc, ok := stream["grpcSettings"].(map[string]any); ok {
		params["network"] = "grpc"
		setParam(params, "serviceName", firstJSONString(grpc, "serviceName", "service_name"))
	}
	if httpSettings, ok := stream["httpSettings"].(map[string]any); ok {
		params["network"] = "http"
		setParam(params, "path", firstJSONString(httpSettings, "path"))
		if hosts := jsonStringList(httpSettings["host"]); len(hosts) > 0 {
			params["host"] = strings.Join(hosts, ",")
		}
	}
	if upgrade, ok := stream["httpupgradeSettings"].(map[string]any); ok {
		params["network"] = "httpupgrade"
		setParam(params, "path", firstJSONString(upgrade, "path"))
		setParam(params, "host", firstJSONString(upgrade, "host"))
	}
}

func normalizeJSONProtocol(protocol string) string {
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case "shadowsocks":
		return "ss"
	case "hy2":
		return "hysteria2"
	case "socks":
		return "socks5"
	default:
		return strings.ToLower(strings.TrimSpace(protocol))
	}
}

func firstJSONString(obj map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := obj[key]; ok {
			if text := jsonScalarString(value); text != "" {
				return text
			}
		}
	}
	return ""
}

func firstJSONInt(obj map[string]any, keys ...string) int {
	for _, key := range keys {
		if value, ok := obj[key]; ok {
			if n, err := strconv.Atoi(jsonScalarString(value)); err == nil {
				return n
			}
		}
	}
	return 0
}

func jsonScalarString(value any) string {
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case json.Number:
		return v.String()
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	default:
		return ""
	}
}

func jsonStringList(value any) []string {
	switch v := value.(type) {
	case string:
		if strings.TrimSpace(v) == "" {
			return nil
		}
		return []string{strings.TrimSpace(v)}
	case []any:
		var out []string
		for _, item := range v {
			if text := jsonScalarString(item); text != "" {
				out = append(out, text)
			}
		}
		return out
	default:
		return nil
	}
}

func firstPortFromRanges(ranges []string) int {
	for _, item := range ranges {
		start, _, _ := strings.Cut(item, ":")
		start, _, _ = strings.Cut(start, "-")
		if port, err := strconv.Atoi(strings.TrimSpace(start)); err == nil {
			return port
		}
	}
	return 0
}

func setParam(params map[string]string, key, value string) {
	if strings.TrimSpace(value) != "" && params[key] == "" {
		params[key] = strings.TrimSpace(value)
	}
}
