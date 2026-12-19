//go:build !windows

package plugin

import (
	"os/exec"
	"syscall"
)

// setProcessGroup 让插件成为独立进程组组长，停止时整组发信号，
// 避免插件拉起的子进程（模型服务等）成为孤儿。
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// signalProcessGroup 向插件进程组发信号；force=false 为 SIGTERM，true 为 SIGKILL。
func signalProcessGroup(cmd *exec.Cmd, force bool) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	sig := syscall.SIGTERM
	if force {
		sig = syscall.SIGKILL
	}
	if err := syscall.Kill(-cmd.Process.Pid, sig); err != nil {
		_ = cmd.Process.Signal(sig)
	}
}
