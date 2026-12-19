//go:build !windows

package main

import "os/exec"

// 非 Windows 桌面入口在终端里跑，始终视为有控制台，报错直接打印；
// 无弹窗、无子进程窗口可藏。
func hasConsoleWindow() bool { return true }

func showMessageBox(title, msg string, isError bool) {}

func hideCmdWindow(cmd *exec.Cmd) {}
