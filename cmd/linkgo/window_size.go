package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// 独立窗口大小和位置：默认 460×640（920 先减少四分之一到 690，
// 再减少三分之一，高度不变），可拖四边和右下角缩小到 420×440；
// 上次大小和位置单独
// 存在数据目录 window-size.json，不碰 state.json 里的订阅、节点和
// 设置，覆盖升级旧数据不丢。
const (
	defaultWindowWidth  = 460
	defaultWindowHeight = 640
	minWindowWidth      = 420
	minWindowHeight     = 440
	// 存档格式版本。旧存档升级时逐步变窄（高度不变）：
	// v2 之前先减少四分之一，v3 之前再减少三分之一；
	// 之后按新宽度记住，不会每次打开都再变窄。
	windowSizeFormatVersion = 3
)

type windowSize struct {
	V      int  `json:"v,omitempty"`
	Width  int  `json:"width"`
	Height int  `json:"height"`
	X      *int `json:"x,omitempty"`
	Y      *int `json:"y,omitempty"`
}

func windowSizePath(dataDir string) string {
	return filepath.Join(dataDir, "window-size.json")
}

// clampWindowSize 把大小夹到 [最小, 屏幕-40] 内；屏幕太小时不超屏幕。
func clampWindowSize(size windowSize, screenW, screenH int) windowSize {
	if size.Width <= 0 {
		size.Width = defaultWindowWidth
	}
	if size.Height <= 0 {
		size.Height = defaultWindowHeight
	}
	maxW, maxH := screenW-40, screenH-40
	if maxW > 0 && size.Width > maxW {
		size.Width = maxW
	}
	if maxH > 0 && size.Height > maxH {
		size.Height = maxH
	}
	if size.Width < minWindowWidth {
		size.Width = minWindowWidth
	}
	if size.Height < minWindowHeight {
		size.Height = minWindowHeight
	}
	if screenW > 0 && size.Width > screenW {
		size.Width = screenW
	}
	if screenH > 0 && size.Height > screenH {
		size.Height = screenH
	}
	return size
}

// clampWindowPosition 把位置夹到屏幕内：标题栏至少留 120px 可拖、
// 顶部不藏到屏幕外；换了小屏幕/拔了显示器也不会找不到窗口。
func clampWindowPosition(size windowSize, screenW, screenH int) windowSize {
	if size.X == nil || size.Y == nil {
		size.X, size.Y = nil, nil
		return size
	}
	x, y := *size.X, *size.Y
	if screenW > 0 {
		if x > screenW-120 {
			x = screenW - 120
		}
		if x < -(size.Width - 120) {
			x = -(size.Width - 120)
		}
	}
	if y < 0 {
		y = 0
	}
	if screenH > 0 && y > screenH-60 {
		y = screenH - 60
	}
	size.X, size.Y = &x, &y
	return size
}

// loadWindowSize 读上次保存的大小和位置；没存过或文件坏了用默认。
func loadWindowSize(dataDir string, screenW, screenH int) windowSize {
	def := clampWindowSize(windowSize{Width: defaultWindowWidth, Height: defaultWindowHeight}, screenW, screenH)
	data, err := os.ReadFile(windowSizePath(dataDir))
	if err != nil {
		return def
	}
	var size windowSize
	if err := json.Unmarshal(data, &size); err != nil {
		return def
	}
	if size.Width > 0 && size.V < 2 {
		size.Width = size.Width * 3 / 4 // 先减少四分之一
	}
	if size.Width > 0 && size.V < windowSizeFormatVersion {
		size.Width = size.Width * 2 / 3 // 再减少三分之一
	}
	size = clampWindowSize(size, screenW, screenH)
	return clampWindowPosition(size, screenW, screenH)
}

// saveWindowSize 原子写 window-size.json（先写临时文件再改名），
// 写一半断电也不会把文件写坏。只存宽高和位置，不存节点/账号信息。
func saveWindowSize(dataDir string, size windowSize) error {
	if size.Width < minWindowWidth || size.Height < minWindowHeight {
		return nil // 最小化/异常尺寸不记，保留上次正常大小和位置
	}
	size.V = windowSizeFormatVersion
	data, err := json.Marshal(size)
	if err != nil {
		return err
	}
	tmp := windowSizePath(dataDir) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, windowSizePath(dataDir))
}
