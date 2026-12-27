package cli

import (
	"os"
	"syscall"
)

func groupHoldProbe(args []string) {
	if len(args) < 2 || args[0] != "hold" || args[1] != "ask" && args[1] != "places" ||
		os.Getenv("COSWITCH_HOLD_PROBE") != "1" || os.Getenv("in_coswitch_plugin") != "" || os.Getenv("in_coswitch_run") != "" {
		return
	}
	// The shell may stop the probe, including plugin children, without signalling the terminal.
	// If we already have a process group, the shell's individual PID fallback still works.
	_ = syscall.Setpgid(0, 0)
	// Nor may what the probe starts keep a pipe of the shell's. zsh hands one down and, after the answer,
	// waits for every process that still holds it, such as the child of a git that is a script.
	for fd := 3; fd < 256; fd++ {
		syscall.CloseOnExec(fd)
	}
}
