//go:build windows

package main

import (
	"os/exec"
	"syscall"
	"unsafe"
)

// Windows 无控制台窗口（GUI 子系统，-H windowsgui）配套：
//   - hasConsoleWindow 判断当前有没有控制台（从终端跑旧构建/调试时有，
//     双击 GUI 版没有）；没有控制台时报错改走弹窗+落盘日志，不静默死。
//   - showMessageBox 用系统 MessageBox 提示启动失败/版本等。
//   - hideCmdWindow 给打开浏览器的子进程加 CREATE_NO_WINDOW，防闪黑框。

var (
	user32            = syscall.NewLazyDLL("user32.dll")
	procMessageBoxW   = user32.NewProc("MessageBoxW")
	procGetConsoleWin = kernel32.NewProc("GetConsoleWindow")
)

const (
	mbOK          = 0x00000000
	mbIconError   = 0x00000010
	mbIconInfo    = 0x00000040
	mbSetForegrnd = 0x00010000
	mbTopMost     = 0x00040000

	createNoWindow = 0x08000000 // CREATE_NO_WINDOW
)

func hasConsoleWindow() bool {
	h, _, _ := procGetConsoleWin.Call()
	return h != 0
}

func showMessageBox(title, msg string, isError bool) {
	t, err1 := syscall.UTF16PtrFromString(title)
	m, err2 := syscall.UTF16PtrFromString(msg)
	if err1 != nil || err2 != nil {
		return
	}
	flags := uintptr(mbOK | mbSetForegrnd | mbTopMost)
	if isError {
		flags |= mbIconError
	} else {
		flags |= mbIconInfo
	}
	_, _, _ = procMessageBoxW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), flags)
}

func hideCmdWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}
