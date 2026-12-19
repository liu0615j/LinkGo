package linkbridge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 以下节点链接全是假数据（example.com / 全零 UUID），仅供解析测试，
// 不是真实节点，软件不内置任何节点。

const fakeSS = "ss://YWVzLTI1Ni1nY206cGFzc3dvcmQ=@example.com:8388"

func resetCore(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	g = &core{mode: "rule"}
	if errText := Configure(dir); errText != "" {
		t.Fatalf("Configure: %s", errText)
	}
	return dir
}

func importOK(t *testing.T, name, content string) importResult {
	t.Helper()
	var r importResult
	if err := json.Unmarshal([]byte(ImportContent(name, content)), &r); err != nil {
		t.Fatal(err)
	}
	if !r.OK {
		t.Fatalf("导入应成功: %+v", r)
	}
	return r
}

func generateOK(t *testing.T) generateResult {
	t.Helper()
	var r generateResult
	if err := json.Unmarshal([]byte(GenerateSingBoxJSON()), &r); err != nil {
		t.Fatal(err)
	}
	if !r.OK {
		t.Fatalf("生成应成功: %+v", r)
	}
	return r
}

func TestImportGenerateStatus(t *testing.T) {
	dir := resetCore(t)
	content := fakeSS + "#假节点甲\n" +
		"not-a-node-line\n" +
		"trojan://password@example.com:443#假节点乙\n"
	r := importOK(t, "测试配置", content)
	if r.NodeCount != 2 || r.SkippedCount != 1 {
		t.Fatalf("导入计数不对: %+v", r)
	}

	// 导入→生成链路：singboxgen 直连，iOS 适配后是 TUN 入站。
	gen := generateOK(t)
	if gen.GeneratedCount != 2 || len(gen.Skipped) != 0 {
		t.Fatalf("生成计数不对: %+v", gen)
	}
	for _, want := range []string{
		`"type": "tun"`, `"tag": "tun-in"`, `"auto_route": true`,
		`"tag": "proxy"`, `"tag": "auto"`, "假节点甲", "假节点乙",
		"geosite-cn", // 规则模式默认规则集
	} {
		if !strings.Contains(gen.ConfigJSON, want) {
			t.Fatalf("生成配置缺少 %s:\n%s", want, gen.ConfigJSON)
		}
	}
	if strings.Contains(gen.ConfigJSON, "mixed-in") {
		t.Fatalf("iOS 配置不应保留桌面 mixed 入站:\n%s", gen.ConfigJSON)
	}
	// 配置必须是合法 JSON 且已落盘（0600，含凭据）。
	var parsed map[string]any
	if err := json.Unmarshal([]byte(gen.ConfigJSON), &parsed); err != nil {
		t.Fatalf("生成配置不是合法 JSON: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, "singbox.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("singbox.json 权限应为 0600，得到 %v", info.Mode().Perm())
	}

	var st map[string]any
	if err := json.Unmarshal([]byte(StatusJSON()), &st); err != nil {
		t.Fatal(err)
	}
	if st["hasProfile"] != true || st["nodeCount"] != float64(2) ||
		st["generatorReady"] != true || st["hasSingBoxConfig"] != true ||
		st["generatedNodeCount"] != float64(2) {
		t.Fatalf("状态不对: %v", st)
	}

	if errText := SelectNode("假节点乙"); errText != "" {
		t.Fatalf("SelectNode: %s", errText)
	}
	gen = generateOK(t)
	if !strings.Contains(gen.ConfigJSON, `"default": "假节点乙"`) {
		t.Fatalf("selector 默认应为选中节点:\n%s", gen.ConfigJSON)
	}
	if errText := SelectNode("不存在"); errText == "" {
		t.Fatal("选不存在的节点应报错")
	}
	if errText := SetMode("bogus"); errText == "" {
		t.Fatal("非法模式应报错")
	}
	if errText := SetMode("global"); errText != "" {
		t.Fatalf("SetMode global: %s", errText)
	}
	gen = generateOK(t)
	if strings.Contains(gen.ConfigJSON, "geosite-cn") {
		t.Fatalf("全局模式不应带国内规则集:\n%s", gen.ConfigJSON)
	}
}

func TestGenerateSkipsUnsupportedExplicitly(t *testing.T) {
	resetCore(t)
	// XHTTP 传输 sing-box 主线不支持：导入成功、生成时明示跳过。
	content := fakeSS + "#可用节点\n" +
		"vless://00000000-0000-0000-0000-000000000000@example.com:443" +
		"?type=xhttp&security=tls#XHTTP节点\n"
	importOK(t, "", content)
	gen := generateOK(t)
	if gen.GeneratedCount != 1 || len(gen.Skipped) != 1 {
		t.Fatalf("应生成 1 个、跳过 1 个: %+v", gen)
	}
	sk := gen.Skipped[0]
	if sk.Name != "XHTTP节点" || sk.Category != "xhttp" || sk.Reason == "" {
		t.Fatalf("跳过信息不对: %+v", sk)
	}
}

func TestGenerateSelectedReservedName(t *testing.T) {
	resetCore(t)
	// 节点名与保留 tag（proxy）撞名：生成器给 tag 加后缀，
	// 桥接层按名字→tag 映射重试，不应报错。
	importOK(t, "", fakeSS+"#proxy\n")
	if errText := SelectNode("proxy"); errText != "" {
		t.Fatalf("SelectNode: %s", errText)
	}
	gen := generateOK(t)
	if !strings.Contains(gen.ConfigJSON, `"default": "proxy (2)"`) {
		t.Fatalf("撞名节点 tag 应带后缀:\n%s", gen.ConfigJSON)
	}
}

func TestGenerateWithoutProfile(t *testing.T) {
	resetCore(t)
	var r generateResult
	if err := json.Unmarshal([]byte(GenerateSingBoxJSON()), &r); err != nil {
		t.Fatal(err)
	}
	if r.OK || !strings.Contains(r.Error, "还没导入节点") {
		t.Fatalf("未导入时生成应如实报错: %+v", r)
	}
}

func TestExtensionReadOnly(t *testing.T) {
	dir := resetCore(t)
	importOK(t, "", fakeSS+"#假节点\n")
	generateOK(t)

	// 模拟扩展进程：只读 Configure，读回 Profile 与已生成配置。
	g = &core{mode: "rule"}
	if errText := ConfigureExtension(dir); errText != "" {
		t.Fatalf("ConfigureExtension: %s", errText)
	}
	if !strings.Contains(StatusJSON(), `"nodeCount":1`) {
		t.Fatalf("扩展只读应读回节点数: %s", StatusJSON())
	}
	read := ReadSingBoxConfigJSON()
	if !strings.Contains(read, `"ok":true`) || !strings.Contains(read, "tun-in") {
		t.Fatalf("扩展应读回 TUN 配置: %s", read)
	}
	// 扩展导入必须先被只读挡下，即使内容本身是坏的
	// （回归：此前先解析，ss://x 报解析错误掩盖只读原因）。
	if out := ImportContent("", "ss://x"); !strings.Contains(out, "扩展进程不能导入") {
		t.Fatalf("扩展进程导入应被拒绝: %s", out)
	}
	if out := ImportSubscription("https://example.com/sub"); !strings.Contains(out, "扩展进程不能导入") {
		t.Fatalf("扩展进程订阅导入应被拒绝（且不发网络请求）: %s", out)
	}
}

// 多条来源：导入两条、删一条，另一条节点保留；状态只显示脱敏标识。
func TestDeleteSource(t *testing.T) {
	resetCore(t)
	importOK(t, "", fakeSS+"#假节点甲\n")
	importOK(t, "", "trojan://password@example.com:443#假节点乙\n")
	var st map[string]any
	if err := json.Unmarshal([]byte(StatusJSON()), &st); err != nil {
		t.Fatal(err)
	}
	sources, _ := st["sources"].([]any)
	if len(sources) != 2 || st["nodeCount"].(float64) != 2 {
		t.Fatalf("应有 2 条来源 2 个节点: %v", st)
	}
	first, _ := sources[0].(map[string]any)
	if errText := DeleteSource(first["id"].(string)); errText != "" {
		t.Fatal(errText)
	}
	if err := json.Unmarshal([]byte(StatusJSON()), &st); err != nil {
		t.Fatal(err)
	}
	sources, _ = st["sources"].([]any)
	if len(sources) != 1 || st["nodeCount"].(float64) != 1 {
		t.Fatalf("删一条后应剩 1 条 1 节点: %v", st)
	}
	if errText := DeleteSource("不存在"); errText == "" {
		t.Fatal("删不存在的来源应报错")
	}
}
