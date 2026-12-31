package appcore

import "testing"

// 覆盖升级保留旧数据：新版仍用同一数据目录和同一 state.json 格式，
// 订阅来源、节点、模式、共享、选中节点和设置开关都不能丢。
// 0.1.24 只把面板从 Edge 改成独立窗口，不动数据目录与持久化格式。
func TestUpgradePreservesPersistedData(t *testing.T) {
	dir := t.TempDir()
	opts := Options{DataDir: dir, DisableRuleSets: true}

	c1, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := c1.ImportText("假配置", fakeNodes); err != nil {
		t.Fatal(err)
	}
	if err := c1.SetMode("global"); err != nil {
		t.Fatal(err)
	}
	if err := c1.SetShare(true); err != nil {
		t.Fatal(err)
	}
	st1 := c1.Status()
	if len(st1.Sources) != 1 || len(st1.Nodes) == 0 {
		t.Fatalf("导入后应有 1 条来源和节点: %+v", st1)
	}
	selected := ""
	for _, n := range st1.Nodes {
		if n.Usable && n.Tag != "" {
			selected = n.Tag
			break
		}
	}
	if selected != "" {
		if err := c1.SelectNode(selected); err != nil {
			t.Fatal(err)
		}
	}
	if err := c1.SetSetting("autoConnect", true); err != nil {
		t.Fatal(err)
	}
	if err := c1.SetSetting("autoReconnect", true); err != nil {
		t.Fatal(err)
	}
	c1.Shutdown()

	// 模拟覆盖升级后第一次打开：同一目录新建 Core。
	c2, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Shutdown()
	st2 := c2.Status()
	if len(st2.Sources) != 1 {
		t.Fatalf("升级后订阅来源丢了: %+v", st2.Sources)
	}
	if len(st2.Nodes) != len(st1.Nodes) {
		t.Fatalf("升级后节点数变了: %d -> %d", len(st1.Nodes), len(st2.Nodes))
	}
	if st2.Mode != "global" || !st2.Share {
		t.Fatalf("升级后模式/共享丢了: mode=%q share=%v", st2.Mode, st2.Share)
	}
	if selected != "" && st2.SelectedTag != selected {
		t.Fatalf("升级后选中节点丢了: %q -> %q", selected, st2.SelectedTag)
	}
	if !st2.AutoConnect || !st2.AutoReconnect {
		t.Fatalf("升级后设置开关丢了: autoConnect=%v autoReconnect=%v",
			st2.AutoConnect, st2.AutoReconnect)
	}
}
