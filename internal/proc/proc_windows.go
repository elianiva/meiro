//go:build windows

package proc

import (
	"os/exec"
	"strconv"
	"syscall"
)

func hardenCommand(cmd *exec.Cmd) {
	hideWindow(cmd)
	cmd.Cancel = func() error {
		kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
		hideWindow(kill)
		return kill.Run()
	}
}

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
