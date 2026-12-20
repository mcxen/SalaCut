//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// hideConsole keeps ffmpeg/ffprobe from flashing a console window when the
// GUI app spawns them on Windows.
func hideConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
