package process

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// processes are all that run, each with its parent.
func processes() map[int]int {
	out := map[int]int{}
	files, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, file := range files {
		fields := stat(file)
		pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(file)))
		if len(fields) > 1 {
			out[pid], _ = strconv.Atoi(fields[1])
		}
	}
	return out
}

// gone says whether a process has ended, also while the one that started it has not asked how.
func gone(pid int) bool {
	fields := stat("/proc/" + strconv.Itoa(pid) + "/stat")
	return len(fields) == 0 || fields[0] == "Z" || fields[0] == "X"
}

// still says whether a process is held, or has ended.
func still(pid int) bool {
	fields := stat("/proc/" + strconv.Itoa(pid) + "/stat")
	return len(fields) == 0 || strings.Contains("TtZX", fields[0])
}

// stat is what the system says of a process from its state on, and its parent next. It is nothing once that is gone.
func stat(file string) []string {
	b, _ := os.ReadFile(file) // it may have ended since
	// pid (name) state parent ...: a name can have spaces and brackets.
	return strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
}

// arguments are those of a process with zeros between them, "" when nobody can say.
func arguments(pid int) string {
	b, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline") // it may have ended since
	return strings.TrimSuffix(string(b), "\x00")
}

// environment is that of a process when it started, nothing when nobody can say.
func environment(pid int) []string {
	b, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ") // it may have ended since
	return strings.Split(string(b), "\x00")
}

// program is the file a process runs. Where nobody may say, it is a name that nobody may read.
func program(pid int) string {
	link := "/proc/" + strconv.Itoa(pid) + "/exe"
	if file, err := os.Readlink(link); err == nil {
		return file
	}
	return link
}
