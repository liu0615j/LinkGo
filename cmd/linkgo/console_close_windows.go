//go:build windows

package main

import "syscall"

// Windows 控制台关闭事件处理：用户直接点控制台窗口的 X、注销或关机时，
// Go 的 os/signal 收不到这些事件（它只管 Ctrl+C/Ctrl+Break），
// 不处理的话进程被系统直接结束，系统代理可能残留指向已死的引擎端口。
// 这里注册 SetConsoleCtrlHandler，在关闭/注销/关机事件里先清理
// （恢复系统代理、停引擎）再退出；系统给的时间有限，清理须快——
// 恢复注册表与杀引擎子进程都是毫秒级，够用。
// Ctrl+C/Ctrl+Break 返回 0 不处理，继续走 os/signal 的统一清理。
// 任务管理器「结束任务」/断电仍无机会清理，靠启动残留恢复兜底
// （internal/appcore/sysproxy_recovery.go）。
// 本文件只经 Windows 交叉编译+vet，未在 Windows 真机验证。

var (
	kernel32                  = syscall.NewLazyDLL("kernel32.dll")
	procSetConsoleCtrlHandler = kernel32.NewProc("SetConsoleCtrlHandler")
)

const (
	ctrlCloseEvent    = 2 // CTRL_CLOSE_EVENT：点 X 关控制台窗口
	ctrlLogoffEvent   = 5 // CTRL_LOGOFF_EVENT：注销
	ctrlShutdownEvent = 6 // CTRL_SHUTDOWN_EVENT：关机
)

func registerConsoleCloseHandler(onClose func()) {
	handler := syscall.NewCallback(func(ctrlType uintptr) uintptr {
		switch ctrlType {
		case ctrlCloseEvent, ctrlLogoffEvent, ctrlShutdownEvent:
			onClose()
			return 1 // 已处理
		}
		return 0 // Ctrl+C 等交给 os/signal
	})
	_, _, _ = procSetConsoleCtrlHandler.Call(handler, 1)
}
