package process

import (
	"bytes"
	"encoding/binary"
	"os"

	"golang.org/x/sys/unix"
)

const hasExeced = 0x4000 // P_EXEC of sys/proc.h

// processes are the user's. A sandbox may refuse to say.
func processes() map[int]process {
	list, err := unix.SysctlKinfoProcSlice("kern.proc.uid", os.Getuid())
	if err != nil {
		return nil
	}
	out := map[int]process{}
	for _, p := range list {
		out[int(p.Proc.P_pid)] = process{int(p.Eproc.Ppid), p.Proc.P_flag&hasExeced == 0}
	}
	return out
}

// commandLine is what a process was started with, "" when nobody can say.
func commandLine(pid int) string {
	// The number of arguments in four bytes, the program's file, zeros, the arguments, the environment.
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(raw) < 4 {
		return ""
	}
	count := int(binary.LittleEndian.Uint32(raw))
	file, rest, _ := bytes.Cut(raw[4:], []byte{0})
	args := bytes.SplitN(bytes.TrimLeft(rest, "\x00"), []byte{0}, count+1)
	return string(file) + "\x00" + string(bytes.Join(args[:min(count, len(args))], []byte{0}))
}
