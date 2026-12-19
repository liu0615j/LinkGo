//go:build !windows

package appcore

import (
	"os"
	"os/exec"
	"syscall"
)

// hideWindow 非 Windows 无窗口可藏。
func hideWindow(cmd *exec.Cmd) {}

// terminateProcess 礼貌终止子进程（SIGTERM，sing-box 会自行清理）。
func terminateProcess(p *os.Process) {
	if p != nil {
		_ = p.Signal(syscall.SIGTERM)
	}
}
