//go:build !windows

package main

// 非 Windows 无控制台关闭事件：关终端走 SIGHUP、Ctrl+C 走 SIGINT，
// 都已在 main 里用 os/signal 统一清理，这里 no-op。
func registerConsoleCloseHandler(onClose func()) {}
