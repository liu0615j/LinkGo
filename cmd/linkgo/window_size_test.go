package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowSizeDefaultSmaller(t *testing.T) {
	dir := t.TempDir()
	got := loadWindowSize(dir, 1920, 1080)
	if got != (windowSize{Width: 460, Height: 640}) {
		t.Fatalf("默认窗口应为 460x640（920 先减四分之一再减三分之一，高度不变）, got %+v", got)
	}
}

func TestWindowSizeRemembered(t *testing.T) {
	dir := t.TempDir()
	// 模拟已有旧数据：保存窗口大小不能动 state.json。
	state := []byte(`{"sources":[]}`)
	if err := os.WriteFile(filepath.Join(dir, "state.json"), state, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := saveWindowSize(dir, windowSize{Width: 700, Height: 500, X: intPtr(120), Y: intPtr(80)}); err != nil {
		t.Fatal(err)
	}
	got := loadWindowSize(dir, 1920, 1080)
	if got.Width != 700 || got.Height != 500 || got.X == nil || *got.X != 120 || got.Y == nil || *got.Y != 80 {
		t.Fatalf("应记住上次大小和位置 700x500@(120,80), got %+v", got)
	}
	after, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil || string(after) != string(state) {
		t.Fatalf("保存窗口大小不应改动 state.json: %q %v", after, err)
	}
}

func TestWindowSizeClampAndCorrupt(t *testing.T) {
	dir := t.TempDir()
	if err := saveWindowSize(dir, windowSize{Width: 4000, Height: 3000}); err != nil {
		t.Fatal(err)
	}
	if got := loadWindowSize(dir, 1366, 768); got != (windowSize{V: 3, Width: 1326, Height: 728}) {
		t.Fatalf("超大保存值应夹到屏幕内, got %+v", got)
	}
	if got := clampWindowSize(windowSize{Width: 300, Height: 200}, 1920, 1080); got != (windowSize{Width: 420, Height: 440}) {
		t.Fatalf("过小应夹到最小 420x440, got %+v", got)
	}
	// 最小化尺寸不保存，保留上次正常大小。
	if err := saveWindowSize(dir, windowSize{Width: 160, Height: 28}); err != nil {
		t.Fatal(err)
	}
	if got := loadWindowSize(dir, 1920, 1080); got != (windowSize{V: 3, Width: 1880, Height: 1040}) {
		t.Fatalf("最小化尺寸不应覆盖上次大小, got %+v", got)
	}
	// 文件坏了回默认，不报错打不开窗口。
	if err := os.WriteFile(windowSizePath(dir), []byte("{坏了"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadWindowSize(dir, 1920, 1080); got != (windowSize{Width: 460, Height: 640}) {
		t.Fatalf("坏文件应回默认 460x640, got %+v", got)
	}
}

func intPtr(v int) *int { return &v }

func TestWindowSizeOldDefaultMigratesNarrower(t *testing.T) {
	dir := t.TempDir()
	// 旧版存下的宽度（无格式版本）升级时先减四分之一再减三分之一，
	// 高度保持不变：920 -> 460，手动拖过的 1000 -> 500。
	if err := os.WriteFile(windowSizePath(dir), []byte(`{"width":920,"height":640}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := loadWindowSize(dir, 1920, 1080)
	if got.Width != 460 || got.Height != 640 {
		t.Fatalf("旧宽度应迁移为 460x640, got %+v", got)
	}
	if err := os.WriteFile(windowSizePath(dir), []byte(`{"width":1000,"height":700,"x":50,"y":40}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got = loadWindowSize(dir, 1920, 1080)
	if got.Width != 500 || got.Height != 700 {
		t.Fatalf("手动拖过的旧宽度也应变窄到 500x700, got %+v", got)
	}
	// 保存后带新格式版本，再打开不会重复变窄。
	if err := saveWindowSize(dir, got); err != nil {
		t.Fatal(err)
	}
	if again := loadWindowSize(dir, 1920, 1080); again.Width != 500 {
		t.Fatalf("变窄只能一次，再打开应保持 500, got %+v", again)
	}
	// 0.1.27 已变窄过的存档（v2，690 宽）再减少三分之一到 460。
	if err := os.WriteFile(windowSizePath(dir), []byte(`{"v":2,"width":690,"height":640,"x":50,"y":40}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadWindowSize(dir, 1920, 1080); got.Width != 460 || got.Height != 640 {
		t.Fatalf("v2 的 690 应再变窄到 460x640, got %+v", got)
	}
	// 手动拖过的位置在屏幕外时夹回屏幕内，标题栏找得到。
	if err := saveWindowSize(dir, windowSize{Width: 460, Height: 640, X: intPtr(5000), Y: intPtr(-50)}); err != nil {
		t.Fatal(err)
	}
	got = loadWindowSize(dir, 1366, 768)
	if got.X == nil || *got.X != 1246 || got.Y == nil || *got.Y != 0 {
		t.Fatalf("屏幕外位置应夹回屏幕内, got %+v", got)
	}
}
