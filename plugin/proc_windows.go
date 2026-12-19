//go:build windows

package plugin

import "os/exec"

// Windows 无 Unix 进程组语义，退回单进程信号（插件子进程需插件自行清理）。
func setProcessGroup(cmd *exec.Cmd) {}

func signalProcessGroup(cmd *exec.Cmd, force bool) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	// Windows 上 Process.Signal 仅支持 Kill。
	_ = cmd.Process.Kill()
}
