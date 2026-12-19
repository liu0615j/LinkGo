package appcore

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 长按菜单「更新订阅」：重新抓取刷新这一条，流量/到期从响应头显示，
// 节点带所属来源 id 供分组展开；手动导入更新如实报错。
func TestUpdateSourceAndTraffic(t *testing.T) {
	body := base64.StdEncoding.EncodeToString([]byte(fakeNodes))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Subscription-Userinfo",
			"upload=1024; download=2048; total=107374182400; expire=1893456000")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	c := newTestCore(t, Options{})
	if err := c.ImportURL(t.Context(), srv.URL+"/sub?token=<redacted>"); err != nil {
		t.Fatal(err)
	}
	if err := c.ImportText("", fakeNodeC); err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	if len(st.Sources) != 2 {
		t.Fatalf("应有 2 条来源: %+v", st.Sources)
	}
	sub := st.Sources[0]
	if sub.Upload != 1024 || sub.Download != 2048 ||
		sub.Total != 107374182400 || sub.Expire != 1893456000 {
		t.Fatalf("流量/到期未解析: %+v", sub)
	}
	for _, n := range st.Nodes {
		want := sub.ID
		if n.Name == "假节点C" {
			want = st.Sources[1].ID
		}
		if n.SourceID != want {
			t.Fatalf("节点 %s 来源不对: %q want %q", n.Name, n.SourceID, want)
		}
	}
	// 更新订阅：仍是同一条、节点数不变。
	if err := c.UpdateSource(t.Context(), sub.ID); err != nil {
		t.Fatal(err)
	}
	st = c.Status()
	if len(st.Sources) != 2 || st.Sources[0].ID != sub.ID || len(st.Nodes) != 3 {
		t.Fatalf("更新后应仍 2 条 3 节点: sources=%+v nodes=%d", st.Sources, len(st.Nodes))
	}
	// 手动导入不能更新。
	err := c.UpdateSource(t.Context(), st.Sources[1].ID)
	if err == nil || !strings.Contains(err.Error(), "手动导入") {
		t.Fatalf("手动导入更新应报错, got %v", err)
	}
	if err := c.UpdateSource(t.Context(), "不存在"); err == nil {
		t.Fatal("更新不存在的来源应报错")
	}
	for _, line := range c.Logs() {
		if strings.Contains(line, "secret-token-xyz") {
			t.Fatalf("日志泄漏订阅 token: %s", line)
		}
	}
}
