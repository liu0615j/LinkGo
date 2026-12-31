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

// 长错误提示不能再用 999px 圆角撑成大黑圆圈遮住页面。
func TestPanelLongToastIsReadableRectangle(t *testing.T) {
	for _, want := range []string{
		"border-radius: 14px",
		"max-width: min(88vw, 560px)",
		"max-height: 42vh",
		"overflow-y: auto",
		"length > 42 ? 9000 : 3000",
	} {
		if !bytes.Contains(panelHTML, []byte(want)) {
			t.Fatalf("panel.html 缺少长提示样式 %q", want)
		}
	}
	start := bytes.Index(panelHTML, []byte("#toast {"))
	end := -1
	if start >= 0 {
		end = bytes.Index(panelHTML[start:], []byte("#toast.show"))
	}
	if start < 0 || end < 0 || bytes.Contains(panelHTML[start:start+end], []byte("999px")) {
		t.Fatal("panel.html 的 #toast 仍有会把长提示撑成圆圈的 999px 圆角")
	}
}

// 导入/更新订阅的面板等待时间必须比后端抓取总超时（一分钟）长，
// 还要留连接中导入后重新连接的时间。默认 30 秒会先掐断请求，
// 第二条订阅还没抓完就报超时（2026-12-31 真机回报）。
func TestPanelImportWaitsLongEnough(t *testing.T) {
	for _, want := range []string{
		"act('/api/import', { url: v }, '导入完成', false, 90000)",
		"act('/api/update-source', { id: id }, '订阅已更新', false, 90000)",
		"act('/api/update-source', { id: el.dataset.refreshSource }, '订阅已更新', false, 90000)",
		"正在导入…",
		"连接中也能导入第二条",
	} {
		if !bytes.Contains(panelHTML, []byte(want)) {
			t.Fatalf("panel.html 缺少导入等待设置 %q", want)
		}
	}
}
