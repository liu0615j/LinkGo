package configimport

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestParseContentURIsWithStatusLines(t *testing.T) {
	content := "流量：已用 1 GB / 总量 10 GB\n" +
		"到期：2099-01-01\n" +
		"vless://" + fakeUUID + "@edge.example.com:443?security=tls&type=ws&host=edge.example.com&path=%2Fws%3Fed%3D2048#优选节点\n" +
		"说明：不要把订阅链接发给别人\n"
	profile, err := ParseContent("假订阅", []byte(content))
	if err != nil {
		t.Fatalf("带状态行的节点列表应能解析: %v", err)
	}
	if len(profile.Nodes) != 1 || profile.Nodes[0].Protocol != "vless" {
		t.Fatalf("应解析出 1 个 vless 节点: %+v", profile.Nodes)
	}
}

func TestParseContentBase64WithStatusLines(t *testing.T) {
	plain := "trojan://fake-password@a.example.com:443?sni=a.example.com#假节点A\n"
	encoded := base64.StdEncoding.EncodeToString([]byte(plain))
	content := "Subscription-Userinfo: upload=0; download=0; total=10737418240\n" + encoded + "\n更新时间：刚刚\n"
	profile, err := ParseContent("假订阅", []byte(content))
	if err != nil {
		t.Fatalf("状态行混着 base64 应能解析: %v", err)
	}
	if profile.DetectedFormat != SourceBase64List || len(profile.Nodes) != 1 {
		t.Fatalf("应识别为 base64-list 且有 1 个节点: %+v", profile)
	}
}

func TestParseContentSingBoxJSON(t *testing.T) {
	content := `{
		"outbounds": [
			{"type":"selector","tag":"proxy","outbounds":["edge"]},
			{
				"type":"vless","tag":"edge","server":"203.0.113.8","server_port":443,
				"uuid":"` + fakeUUID + `",
				"tls":{"enabled":true,"server_name":"edge.example.com","insecure":false,"alpn":["http/1.1"],"utls":{"enabled":true,"fingerprint":"chrome"}},
				"transport":{"type":"ws","path":"/ws?ed=2048","headers":{"Host":"edge.example.com"},"max_early_data":2048,"early_data_header_name":"Sec-WebSocket-Protocol"}
			},
			{
				"type":"shadowsocks","tag":"ss-node","server":"ss.example.com","server_port":8388,
				"method":"aes-256-gcm","password":"fake-password"
			}
		]
	}`
	profile, err := ParseContent("假 sing-box", []byte(content))
	if err != nil {
		t.Fatalf("sing-box JSON 应能解析: %v", err)
	}
	if profile.DetectedFormat != SourceSingBoxJSON || len(profile.Nodes) != 2 {
		t.Fatalf("应识别为 singbox-json 且跳过 selector: %+v", profile)
	}
	node := profile.Nodes[0]
	if node.Params["uuid"] != fakeUUID || node.Params["security"] != "tls" ||
		node.Params["sni"] != "edge.example.com" || node.Params["network"] != "ws" ||
		node.Params["host"] != "edge.example.com" || node.Params["max-early-data"] != "2048" {
		t.Fatalf("sing-box 节点参数映射不完整: %+v", node)
	}
}

func TestParseContentSIP008JSON(t *testing.T) {
	content := `{"version":1,"servers":[{
		"server":"ss.example.com","server_port":8388,"password":"fake-password",
		"method":"chacha20-ietf-poly1305","plugin":"obfs-local",
		"plugin_opts":"obfs=http;obfs-host=cdn.example.com","remarks":"假 SS"
	}]}`
	profile, err := ParseContent("假 SIP008", []byte(content))
	if err != nil {
		t.Fatalf("SIP008 JSON 应能解析: %v", err)
	}
	if len(profile.Nodes) != 1 || profile.Nodes[0].Protocol != "ss" ||
		profile.Nodes[0].Params["plugin_opts"] == "" {
		t.Fatalf("SIP008 节点不正确: %+v", profile.Nodes)
	}
}

func TestParseContentSurgeAndQuantumult(t *testing.T) {
	surge := "优选节点 = vmess, edge.example.com, 443, username=" + fakeUUID +
		", tls=true, ws=true, ws-path=/ws, ws-headers=Host:edge.example.com, sni=edge.example.com\n"
	profile, err := ParseContent("假 Surge", []byte(surge))
	if err != nil {
		t.Fatalf("Surge 节点行应能解析: %v", err)
	}
	if len(profile.Nodes) != 1 || profile.Nodes[0].Params["uuid"] != fakeUUID ||
		profile.Nodes[0].Params["network"] != "ws" || profile.Nodes[0].Params["host"] != "edge.example.com" {
		t.Fatalf("Surge 节点不正确: %+v", profile.Nodes)
	}

	quanx := "vmess=edge.example.com:443, method=none, password=" + fakeUUID +
		", obfs=wss, obfs-host=edge.example.com, obfs-uri=/ws, tag=优选节点\n"
	profile, err = ParseContent("假 Quantumult", []byte(quanx))
	if err != nil {
		t.Fatalf("Quantumult X 节点行应能解析: %v", err)
	}
	if len(profile.Nodes) != 1 || profile.Nodes[0].Name != "优选节点" ||
		profile.Nodes[0].Params["uuid"] != fakeUUID || profile.Nodes[0].Params["network"] != "ws" {
		t.Fatalf("Quantumult X 节点不正确: %+v", profile.Nodes)
	}
}

func TestParseContentHTMLDiagnosticDoesNotEchoContent(t *testing.T) {
	_, err := ParseContent("假订阅", []byte("<!doctype html><html><body>secret-token-value</body></html>"))
	if err == nil {
		t.Fatal("网页内容应报无法识别")
	}
	if !strings.Contains(err.Error(), "看起来像网页") || strings.Contains(err.Error(), "secret-token-value") {
		t.Fatalf("错误应只给类型诊断、不回显内容: %v", err)
	}
}
