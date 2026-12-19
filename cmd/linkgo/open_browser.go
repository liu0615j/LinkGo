package main

import (
	"fmt"
	"os/exec"
	"runtime"
)

// browserCommand 返回用默认浏览器打开 url 的命令（纯函数，可测）。
// url 只由本程序拼出（http://127.0.0.1:端口），不含用户输入，无注入面。
// Windows 用 rundll32 的 FileProtocolHandler，不经 cmd /c，
// 避免 start 命令对 & 等字符的转义问题，也不会多闪一个黑窗口。
func browserCommand(goos, url string) (name string, args []string, ok bool) {
	switch goos {
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", url}, true
	case "darwin":
		return "open", []string{url}, true
	case "linux":
		return "xdg-open", []string{url}, true
	}
	return "", nil, false
}

// openBrowser 用系统默认浏览器打开面板。失败只返回错误，
// 调用方打印手动地址，不阻止程序运行。
func openBrowser(url string) error {
	name, args, ok := browserCommand(runtime.GOOS, url)
	if !ok {
		return fmt.Errorf("当前平台 %s 不支持自动打开浏览器", runtime.GOOS)
	}
	cmd := exec.Command(name, args...)
	hideCmdWindow(cmd) // Windows 下防 rundll32 闪黑框，其余平台 no-op
	if err := cmd.Start(); err != nil {
		return err
	}
	// 回收子进程，避免僵尸；打开浏览器本身是即发即忘。
	go func() { _ = cmd.Wait() }()
	return nil
}
