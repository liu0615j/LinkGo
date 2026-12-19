package appcore

import (
	"context"
	"net"
	"strconv"
	"strings"
	"testing"
)

func TestTestDelays(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port

	c, err := New(Options{DataDir: t.TempDir(), DisableRuleSets: true})
	if err != nil {
		t.Fatal(err)
	}
	// 假节点：一个连得上（本机监听），一个连不上（本机未监听端口）。
	text := "trojan://pass@127.0.0.1:" + strconv.Itoa(port) + "#good\n" +
		"trojan://pass@127.0.0.1:1#bad"
	if err := c.ImportText("test", text); err != nil {
		t.Fatal(err)
	}
	if err := c.TestDelays(context.Background()); err != nil {
		t.Fatal(err)
	}
	st := c.Status()
	var good, bad *NodeInfo
	for i := range st.Nodes {
		switch st.Nodes[i].Name {
		case "good":
			good = &st.Nodes[i]
		case "bad":
			bad = &st.Nodes[i]
		}
	}
	if good == nil || good.DelayState != "ok" || good.DelayMs == nil {
		t.Fatalf("连得上的节点应有延迟: %+v", good)
	}
	if bad == nil || bad.DelayState == "ok" || bad.DelayMs != nil {
		t.Fatalf("连不上的节点不应有假延迟: %+v", bad)
	}
	// 换配置后旧延迟清空。
	if err := c.ImportText("test2", "trojan://pass@example.com:443#x"); err != nil {
		t.Fatal(err)
	}
	for _, n := range c.Status().Nodes {
		if n.DelayState != "" || n.DelayMs != nil {
			t.Fatalf("导入新配置后延迟应清空: %+v", n)
		}
	}
	if !strings.Contains(AppVersion, "0.1.") {
		t.Fatalf("版本异常: %s", AppVersion)
	}
}
