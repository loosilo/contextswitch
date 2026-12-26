// Package process finds the processes started from one, those it was started from, and ends all below one.
package process

import (
	"os"
	"syscall"
)

// below lists pid and the processes started from it, each after the one that started it. It is pid alone
// where the system does not say.
func below(pid int) (pids []int, parents map[int]int) {
	parents = processes()
	children := map[int][]int{}
	for p, parent := range parents {
		children[parent] = append(children[parent], p)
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
	return pids, parents
}

// Nested says whether as many as times of the programs that is tells run inside one another, from pid down. It
// is given a program's file and its arguments, the program first, with zeros between them, and is not asked at
// all while nothing is that deep.
func Nested(pid, times int, is func(file, args string) bool) bool {
	pids, parents := below(pid)
	levels, deepest := map[int]int{}, 0
	for _, p := range pids {
		levels[p] = levels[parents[p]] + 1
		deepest = max(deepest, levels[p])
	}
	if deepest < times {
		return false
	}
	found := map[int]int{}
	for _, p := range pids {
		found[p] = found[parents[p]]
		if is(program(p), arguments(p)) {
			found[p]++
		}
		if found[p] >= times {
			return true
		}
	}
	return false
}

// Within says whether pid is above this process: it started it, or what started it. Where the system does not
// list the processes, it says whether pid runs at all.
func Within(pid int) bool {
	parents := processes()
	if parents == nil {
		return syscall.Kill(pid, 0) != syscall.ESRCH
	}
	for at := os.Getpid(); at > 0; at = parents[at] {
		if at == pid {
			return true
		}
	}
	return false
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
