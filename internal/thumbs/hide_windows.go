package thumbs

import (
	"os/exec"
	"syscall"
)

// hideWindow stops a console window flashing when the GUI build runs ffmpeg.
func hideWindow(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}
