package process

import (
	"encoding/binary"
	"fmt"
	"strings"

	"golang.org/x/sys/unix"
)

// processes are all that run, each with its parent. A sandbox may refuse to say.
func processes() map[int]int {
	list, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil
	}
	out := map[int]int{}
	for _, p := range list {
		out[int(p.Proc.P_pid)] = int(p.Eproc.Ppid)
	}
	return out
}

// States of a process in sys/proc.h.
const (
	stopped = 4 // SSTOP
	zombie  = 5 // SZOMB
)

// gone says whether a process has ended, also while the one that started it has not asked how.
func gone(pid int) bool {
	p, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	return err != nil || p.Proc.P_stat == zombie
}

// still says whether a process is held, or has ended.
func still(pid int) bool {
	p, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	return err != nil || p.Proc.P_stat == stopped || p.Proc.P_stat == zombie
}

// started is the file of the program a process runs, its arguments and its environment, as they were when it
// started; nothing when nobody can say.
func started(pid int) (file string, args, env []string) {
	// The number of arguments in four bytes, the file, zeros, the arguments, the environment.
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(raw) < 4 {
		return "", nil, nil
	}
	file, rest, _ := strings.Cut(string(raw[4:]), "\x00")
	all := strings.Split(strings.TrimLeft(rest, "\x00"), "\x00")
	count := min(int(binary.LittleEndian.Uint32(raw)), len(all))
	return file, all[:count], all[count:]
}

// arguments are those of a process with zeros between them, "" when nobody can say.
func arguments(pid int) string {
	_, args, _ := started(pid)
	return strings.Join(args, "\x00")
}

// environment is that of a process when it started, nothing when nobody can say.
func environment(pid int) []string {
	_, _, env := started(pid)
	return env
}

// program is the file a process runs. The path it was started with may be relative to a folder nobody knows by
// now, so it is the file's device and number, which come after the environment, as macOS opens them.
func program(pid int) string {
	file, _, env := started(pid)
	for _, v := range env {
		var device, number uint64
		if n, _ := fmt.Sscanf(v, "executable_file=0x%x,0x%x", &device, &number); n == 2 {
			file = fmt.Sprintf("/.vol/%d/%d", uint32(device), number)
		}
	}
	return file
}
