//go:build unix

package tui

import (
	"os/exec"
	"syscall"
)

func detachProcess(cmd *exec.Cmd) {
	// Starting a new session disconnects the child from kiv's controlling
	// terminal so closing a tmux popup or terminal never SIGHUPs the viewer.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
