//go:build windows

package appcore

import (
	"os"
	"os/exec"
	"syscall"
)

// hideWindow 隐藏引擎子进程的控制台窗口。
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

// terminateProcess Windows 下子进程没有 SIGTERM 语义，直接 Kill；
// sing-box 是无状态转发进程，强杀不留数据问题（系统代理恢复由我们负责）。
func terminateProcess(p *os.Process) {
	if p != nil {
		_ = p.Kill()
	}
}
