package process

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const forkedOnly = 0x40 // PF_FORKNOEXEC of linux/sched.h

// processes are all that run.
func processes() map[int]process {
	out := map[int]process{}
	files, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			continue // it has ended since
		}
		// pid (name) state parent group session tty its-group flags ...: a name can have spaces and brackets.
		fields := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
		pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(file)))
		if len(fields) > 6 {
			parent, _ := strconv.Atoi(fields[1])
			flags, _ := strconv.Atoi(fields[6])
			out[pid] = process{parent, flags&forkedOnly != 0}
		}
	}
	return out
}

// commandLine is what a process was started with, "" when nobody can say.
func commandLine(pid int) string {
	b, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline") // it may have ended since
	return string(b)
}
