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
		b, err := os.ReadFile(file)
		if err != nil {
			continue // it has ended since
		}
		// pid (name) state parent ...: a name can have spaces and brackets.
		fields := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
		pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(file)))
		if len(fields) > 1 {
			out[pid], _ = strconv.Atoi(fields[1])
		}
	}
	return out
}

// arguments are those of a process with zeros between them, "" when nobody can say.
func arguments(pid int) string {
	b, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline") // it may have ended since
	return strings.TrimSuffix(string(b), "\x00")
}

// program is the file a process runs. Where nobody may say, it is a name that nobody may read.
func program(pid int) string {
	link := "/proc/" + strconv.Itoa(pid) + "/exe"
	if file, err := os.Readlink(link); err == nil {
		return file
	}
	return link
}
