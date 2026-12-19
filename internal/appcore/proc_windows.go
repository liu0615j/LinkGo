//go:build windows

package appcore

import (
	"os"
	"os/exec"
	"syscall"
)

// hideWindow 让引擎子进程不弹控制台窗口：HideWindow 藏窗口，
// CREATE_NO_WINDOW 干脆不给它分配控制台（GUI 版父进程无控制台时，
// 控制台子进程默认会自己新开一个黑框，必须显式禁止）。
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}

// terminateProcess Windows 下子进程没有 SIGTERM 语义，直接 Kill；
// sing-box 是无状态转发进程，强杀不留数据问题（系统代理恢复由我们负责）。
func terminateProcess(p *os.Process) {
	if p != nil {
		_ = p.Kill()
	}
}
