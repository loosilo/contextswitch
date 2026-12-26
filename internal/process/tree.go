// Package process finds the processes started from one, those it was started from, and ends all below one.
package process

import (
	"os"
	"slices"
	"syscall"
	"time"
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

// Stop ends pid and everything started from it.
//
// One that was being started for so long that end did not see it has lost its parent by then, and looks like
// anything else that is new. It is ended when ours says that it is, from its environment and the processes ended
// so far. macOS does not tell the environment of its own programs, sh among them, so one of those is left alone.
func Stop(pid int, ours func(env []string, ended []int) bool) {
	before := processes()
	ended := end(pid)
	if before == nil {
		return // nobody can say what is new
	}
	limit := time.Now().Add(time.Second)
	for quiet := 0; quiet < 5 && time.Now().Before(limit); quiet++ {
		if quiet > 0 {
			time.Sleep(10 * time.Millisecond)
		}
		for p := range processes() {
			if _, old := before[p]; !old && !slices.Contains(ended, p) && ours(environment(p), ended) {
				ended = append(append(ended, p), end(p)...)
				quiet = 0
			}
		}
	}
}

// end holds pid and everything started from it still first: one that is ended while the others run leaves its
// children without a parent, where nobody finds them.
//
// Then each is ended before the one that started it, and is gone before that is. On macOS one that outlives its
// parent goes to launchd. Where that shares the session, as in a job it runs, the system then takes the group for
// abandoned, and as others in it are held it hangs up on all of it: on this process, and on what called it.
func end(pid int) []int {
	var held []int                           // each after the one that started it
	limit := time.Now().Add(3 * time.Second) // one that coswitch may not hold could start others without end
	// One that is just being started shows up a moment later, on a busy machine after more than 40 ms. Then its
	// parent is still there, and it is held too.
	for quiet := 0; quiet < 20 && time.Now().Before(limit); quiet++ {
		if quiet > 0 {
			time.Sleep(10 * time.Millisecond)
		}
		pids, _ := below(pid)
		for _, p := range pids {
			// macOS can forget the hold when it comes just as a process turns into its program, so it is sent
			// until it shows.
			again := !still(p)
			if syscall.Kill(p, syscall.SIGSTOP) != nil {
				continue
			}
			if !slices.Contains(held, p) {
				held, again = append(held, p), true
			}
			if again {
				quiet = 0
			}
		}
	}
	limit = time.Now().Add(time.Second) // for all of them: one that takes long must not keep the others
	for _, p := range slices.Backward(held) {
		_ = syscall.Kill(p, syscall.SIGKILL) // it may be gone already
		for !gone(p) && time.Now().Before(limit) {
			time.Sleep(time.Millisecond)
		}
	}
	return held
}
