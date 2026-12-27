package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/loosilo/contextswitch/internal/safefile"
	"github.com/loosilo/contextswitch/internal/ui"
)

// numberKey is what one number key of Here means.
type numberKey struct {
	Name string `json:"name,omitempty"`
	Was  string `json:"was,omitempty"` // who had it before, until the person has been told
}

// hereNumbers is the number key of each context that has one and, by number, the name a key had
// before it passed to another context. A context keeps its key for as long as it is in the file,
// and a key goes to another only when its own context is not.
func (a *app) hereNumbers() (numbers map[string]int, was map[int]string, err error) {
	numbers, was = map[string]int{}, map[int]string{}
	if len(a.cfg.Order) == 0 {
		return numbers, was, nil
	}
	err = a.changeHereNumbers(func(keys *[ui.HereNumberKeys]numberKey) {
		for i, key := range keys {
			if slices.Contains(a.cfg.Order, key.Name) {
				numbers[key.Name] = i + 1
			}
		}
		waiting := a.waitingForANumber(numbers)
		for i := range keys {
			key, number := &keys[i], i+1
			if numbers[key.Name] != number {
				if len(waiting) == 0 {
					continue // its context may be back before anything needs the key
				}
				if key.Was == "" {
					key.Was = key.Name
				}
				key.Name, waiting = waiting[0], waiting[1:]
				numbers[key.Name] = number
			}
			if key.Was == key.Name {
				key.Was = ""
			}
			if key.Was != "" {
				was[number] = key.Was
			}
		}
	})
	if err != nil {
		return nil, nil, err
	}
	return numbers, was, nil
}

// waitingForANumber lists the contexts without a number that are to have one, first served first:
// all of them while there are keys for all, else those switched to, the most used first.
func (a *app) waitingForANumber(numbers map[string]int) []string {
	out := slices.DeleteFunc(slices.Clone(a.cfg.Order), func(name string) bool { return numbers[name] != 0 })
	if len(a.cfg.Order) <= ui.HereNumberKeys {
		return out
	}
	times := map[string]int{}
	for _, name := range a.switches() {
		times[name]++
	}
	out = slices.DeleteFunc(out, func(name string) bool { return times[name] == 0 })
	slices.SortStableFunc(out, func(x, y string) int { return times[y] - times[x] })
	return out
}

// keepHereNumber forgets who had a key before: the person has been told.
func (a *app) keepHereNumber(number int) error {
	return a.changeHereNumbers(func(keys *[ui.HereNumberKeys]numberKey) { keys[number-1].Was = "" })
}

// changeHereNumbers reads the keys kept for this config file, lets change alter them and saves what
// differs. The lock keeps two terminals from giving out keys at once.
func (a *app) changeHereNumbers(change func(*[ui.HereNumberKeys]numberKey)) error {
	config, err := filepath.Abs(a.cfg.Path)
	if err != nil {
		return err
	}
	if config, err = filepath.EvalSymlinks(config); err != nil {
		return err
	}
	dir := filepath.Join(a.world.StateDir, "here-numbers")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("save the number keys: %w", err)
	}
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("save the number keys: %w", err)
	}
	defer lock.Close() // which unlocks it
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("lock the number keys: %w", err)
	}

	file := filepath.Join(dir, fmt.Sprintf("%x.json", sha256.Sum256([]byte(config))))
	old, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read the number keys: %w", err)
	}
	var keys [ui.HereNumberKeys]numberKey
	if old != nil {
		if err := json.Unmarshal(old, &keys); err != nil {
			return fmt.Errorf("read the number keys in %s: %w\ndelete it to number the contexts afresh", a.short(file), err)
		}
	}
	change(&keys)
	b, err := json.Marshal(keys)
	if err != nil || bytes.Equal(b, old) {
		return err
	}
	if err := safefile.Write(file, b, 0o600); err != nil {
		return fmt.Errorf("save the number keys: %w", err)
	}
	return nil
}
