package main

import (
	"bytes"
	"os"
	"testing"
)

// ui/panel.html 是源文件，cmd/linkgo/panel.html 是 embed 复制件，两份必须一致。
func TestPanelCopyInSync(t *testing.T) {
	src, err := os.ReadFile("../../ui/panel.html")
	if err != nil {
		t.Skipf("读不到 ui/panel.html（脱离仓库运行？）: %v", err)
	}
	if !bytes.Equal(src, panelHTML) {
		t.Fatal("cmd/linkgo/panel.html 与 ui/panel.html 不一致：改完 ui/panel.html 后复制一份过来")
	}
}

// 面板脚本顶层 var 会挂到 window 上：变量名不能与 window 自带属性撞名。
// 2026-12-18 真机根因：var status 与 window.status 撞名，赋值被强制
// 转成字符串 "[object Object]"，status.share/state 永远 undefined，
// 代理共享永远发 enabled:true 关不掉、大圆圈断开也无反应。
func TestPanelNoWindowNameCollision(t *testing.T) {
	for _, bad := range []string{"var status", "var name", "var top", "var parent", "var closed", "var length", "var event"} {
		if bytes.Contains(panelHTML, []byte(bad+" ")) || bytes.Contains(panelHTML, []byte(bad+"=")) || bytes.Contains(panelHTML, []byte(bad+";")) {
			t.Fatalf("panel.html 出现与 window 属性撞名的顶层变量 %q", bad)
		}
	}
	if !bytes.Contains(panelHTML, []byte("(function () {")) {
		t.Fatal("panel.html 脚本应包在 IIFE 里，避免顶层变量挂到 window")
	}
}

// 延迟数字必须按档位变色：JS 给 span 加 delay fast/mid/slow 类，
// CSS 必须有对应颜色。2026-12-19 真机 bug：CSS 写的是 .latency、
// JS 用的是 .delay，类名对不上，延迟数字一直是黑色不变绿。
func TestPanelDelayColors(t *testing.T) {
	for _, want := range []string{
		".delay.fast { color: #16a34a; }",
		".delay.mid { color: #d97706; }",
		".delay.slow { color: #dc2626; }",
		`class="delay`,
	} {
		if !bytes.Contains(panelHTML, []byte(want)) {
			t.Fatalf("panel.html 缺少延迟变色 %q", want)
		}
	}
}

// 订阅分组交互回归：默认收起、点行展开、长按/右键菜单、刷新按钮。
func TestPanelSourceGroups(t *testing.T) {
	for _, want := range []string{
		"data-source-row", "expandedSources", "contextmenu",
		"openSourceMenu", "/api/update-source", "/api/delete-source",
		"data-refresh-source", "点击订阅可以折叠和展开子节点",
	} {
		if !bytes.Contains(panelHTML, []byte(want)) {
			t.Fatalf("panel.html 缺少订阅分组交互 %q", want)
		}
	}
}
