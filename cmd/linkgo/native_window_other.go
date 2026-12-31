//go:build !windows

package main

import "fmt"

// 非 Windows 桌面入口仍用系统浏览器打开面板；独立窗口只做 Windows 版。
type panelWindow interface {
	Run() error
	Show()
	Terminate()
}

func nativePanelSupported() bool { return false }

func newPanelWindow(url, dataDir string, onExit func()) (panelWindow, error) {
	return nil, fmt.Errorf("当前平台没有独立窗口")
}

func confirmRestartExisting(oldVersion string, older bool) bool { return false }
