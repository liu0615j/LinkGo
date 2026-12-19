package appcore

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 全假数据：example.com 节点，不含真实订阅/凭据。
const fakeNodeC = "trojan://fake-password@c.example.com:443?sni=c.example.com#假节点C\n"

func TestDeleteSourceKeepsOthers(t *testing.T) {
	body := base64.StdEncoding.EncodeToString([]byte(fakeNodes))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	c := newTestCore(t, Options{})
	if err := c.ImportURL(t.Context(), srv.URL+"/sub?token=secret-token-xyz"); err != nil {
		t.Fatal(err)
	}
	if err := c.ImportText("", fakeNodeC); err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	if len(st.Sources) != 2 || len(st.Nodes) != 3 {
		t.Fatalf("应有 2 条来源 3 个节点: sources=%+v nodes=%d", st.Sources, len(st.Nodes))
	}
	if st.Sources[0].Kind != "subscription" || st.Sources[1].Kind != "manual" {
		t.Fatalf("来源类别不对: %+v", st.Sources)
	}
	blob, _ := json.Marshal(st)
	if strings.Contains(string(blob), "secret-token-xyz") || strings.Contains(string(blob), "/sub?") {
		t.Fatal("状态里泄漏了订阅链接")
	}
	// 选中手动节点，删订阅后应保留。
	var tagC string
	for _, n := range st.Nodes {
		if n.Name == "假节点C" {
			tagC = n.Tag
		}
	}
	if err := c.SelectNode(tagC); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteSource(st.Sources[0].ID); err != nil {
		t.Fatal(err)
	}
	st = c.Status()
	if len(st.Sources) != 1 || len(st.Nodes) != 1 || st.Nodes[0].Name != "假节点C" {
		t.Fatalf("删订阅后应只剩手动节点: sources=%+v nodes=%+v", st.Sources, st.Nodes)
	}
	if st.SelectedTag != tagC {
		t.Fatalf("选中节点未被删应保留, got %q", st.SelectedTag)
	}
	// 删掉最后一条：空状态。
	if err := c.DeleteSource(st.Sources[0].ID); err != nil {
		t.Fatal(err)
	}
	st = c.Status()
	if st.Profile != nil || len(st.Sources) != 0 || len(st.Nodes) != 0 {
		t.Fatalf("删完应为空状态: %+v", st.Profile)
	}
	if err := c.DeleteSource("不存在"); err == nil {
		t.Fatal("删不存在的来源应报错")
	}
	for _, line := range c.Logs() {
		if strings.Contains(line, "secret-token-xyz") {
			t.Fatalf("日志泄漏订阅 token: %s", line)
		}
	}
}

func TestReimportSameSubscriptionRefreshes(t *testing.T) {
	body := fakeNodeC
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	c := newTestCore(t, Options{})
	url := srv.URL + "/sub?token=fake"
	if err := c.ImportURL(t.Context(), url); err != nil {
		t.Fatal(err)
	}
	body = fakeNodes // 订阅内容变了，同一链接重复导入应刷新同一条
	if err := c.ImportURL(t.Context(), url); err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	if len(st.Sources) != 1 || len(st.Nodes) != 2 {
		t.Fatalf("同链接重复导入应刷新不新增: sources=%d nodes=%d", len(st.Sources), len(st.Nodes))
	}
}

func TestDeleteSourceWhileConnected(t *testing.T) {
	c := newTestCore(t, Options{
		EnginePath:      writeStubEngine(t, ""),
		MixedPort:       freePort(t),
		DisableRuleSets: true,
	})
	if err := c.ImportText("", fakeNodes); err != nil {
		t.Fatal(err)
	}
	if err := c.ImportText("", fakeNodeC); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(); err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	// 连接中删一条、还有节点：重启后保持已连接。
	if err := c.DeleteSource(st.Sources[0].ID); err != nil {
		t.Fatal(err)
	}
	if c.Status().State != StateConnected {
		t.Fatalf("删一条后应仍已连接, got %s", c.Status().State)
	}
	// 连接中删完最后一条：断开并明示。
	st = c.Status()
	if err := c.DeleteSource(st.Sources[0].ID); err != nil {
		t.Fatal(err)
	}
	st = c.Status()
	if st.State != StateDisconnected || !strings.Contains(st.Note, "没有节点") {
		t.Fatalf("删完应断开并明示: state=%s note=%q", st.State, st.Note)
	}
}

func TestLegacyProfileMigratesToSource(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"profile":{"Name":"旧订阅","Source":"subscription","DetectedFormat":"uri-list",` +
		`"SourceURL":"https://sub.example.com/x?token=fake-token","Nodes":[` +
		`{"Name":"假节点C","Protocol":"trojan","Server":"c.example.com","Port":443,` +
		`"Params":{"password":"fake-password"}}]},"mode":"rule","share":false}`
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	c := newTestCore(t, Options{DataDir: dir})
	st := c.Status()
	if len(st.Sources) != 1 || st.Sources[0].Kind != "subscription" ||
		st.Sources[0].Label != "sub.example.com" || len(st.Nodes) != 1 {
		t.Fatalf("旧配置应迁移成一条订阅来源: %+v", st.Sources)
	}
	if err := c.DeleteSource(st.Sources[0].ID); err != nil {
		t.Fatal(err)
	}
	if len(c.Status().Nodes) != 0 {
		t.Fatal("迁移来的来源应可删除")
	}
}
