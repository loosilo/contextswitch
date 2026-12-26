// Package process finds the processes started from one, and ends them all.
package process

import "syscall"

type process struct {
	parent int
	forked bool // it has run no program of its own yet, as a subshell: its command line is its parent's
}

// below lists pid and the processes started from it, each after the one that started it. It is pid alone
// where the system does not say.
func below(pid int) (pids []int, all map[int]process) {
	all = processes()
	children := map[int][]int{}
	for p, one := range all {
		children[one.parent] = append(children[one.parent], p)
	}
	pids = []int{pid}
	seen := map[int]bool{pid: true}
	for i := 0; i < len(pids); i++ {
		for _, p := range children[pids[i]] {
			if !seen[p] {
				seen[p] = true
				pids = append(pids, p)
			}
		}
	}
	return pids, all
}

// Repeats is how many times one command line runs inside itself, from pid down: 1 when none does.
func Repeats(pid int) int {
	pids, all := below(pid)
	lines, most := map[int]string{}, 1
	for _, p := range pids {
		if !all[p].forked {
			lines[p] = commandLine(p)
		}
		n := 0
		for at := p; ; at = all[at].parent {
			if lines[p] != "" && lines[at] == lines[p] {
				n++
			}
			if at == pid {
				break
			}
		}
		most = max(most, n)
	}
	return most
}

// Stop ends pid and everything started from it. Each is held still first: one that is ended while the others
// run leaves its children without a parent, where nobody finds them.
func Stop(pid int) {
	held := map[int]bool{}
	for more := true; more; {
		more = false
		pids, _ := below(pid)
		for _, p := range pids {
			if !held[p] && syscall.Kill(p, syscall.SIGSTOP) == nil {
				held[p], more = true, true
			}
		}
	}
	for p := range held {
		_ = syscall.Kill(p, syscall.SIGKILL) // it may be gone already
	}
}
