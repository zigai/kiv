//go:build !unix

package tui

import "os/exec"

func detachProcess(*exec.Cmd) {}
