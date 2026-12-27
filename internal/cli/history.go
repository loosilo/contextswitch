package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
)

type historyEntry struct {
	At       time.Time         `json:"at"`
	Command  string            `json:"command"`
	Context  string            `json:"context,omitempty"`
	Set      map[string]string `json:"set,omitempty"`
	Reason   string            `json:"reason,omitempty"`
	Terminal string            `json:"terminal"`
}

func (a *app) historyPath() string { return filepath.Join(a.world.StateDir, "history.jsonl") }

func (a *app) logHistory(command string, f terminal.Frame) {
	if plugins.InVersionCheck() { // the history is of what the person ran
		return
	}
	set := map[string]string{}
	raw := a.rawSettings(f)
	for k := range f.Set {
		set[k] = a.logged(raw, k)
	}
	b, _ := json.Marshal(historyEntry{time.Now(), command, f.Context, set, f.Reason, terminalID()})
	// History is best effort: a switch that has happened is not failed for want of its record.
	_ = os.MkdirAll(a.world.StateDir, 0o700)
	if file, err := os.OpenFile(a.historyPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		file.Write(append(b, '\n'))
		file.Close()
	}
}

// historyEntries skips malformed records. Readers choose the scanner's line limit.
func historyEntries(sc *bufio.Scanner) iter.Seq[historyEntry] {
	return func(yield func(historyEntry) bool) {
		for sc.Scan() {
			var entry historyEntry
			if json.Unmarshal(sc.Bytes(), &entry) == nil && !yield(entry) {
				return
			}
		}
	}
}

// recentContexts lists contexts switched to, most recent first, each once.
func (a *app) recentContexts() []string {
	var names []string
	for _, name := range a.switches() {
		names = append(slices.DeleteFunc(names, func(n string) bool { return n == name }), name)
	}
	slices.Reverse(names)
	return names
}

// switches is the context of every switch in the history, oldest first.
func (a *app) switches() []string {
	file, err := os.Open(a.historyPath())
	if err != nil {
		return nil
	}
	defer file.Close()
	var names []string
	sc := bufio.NewScanner(file)
	sc.Buffer(nil, 1<<20)
	for e := range historyEntries(sc) {
		if e.Command == "use" && e.Context != "" {
			names = append(names, e.Context)
		}
	}
	return names
}

func (a *app) historyCmd() *cobra.Command {
	var asJSON bool
	var n int
	cmd := &cobra.Command{
		Use:     "history",
		Short:   "Show past switches and runs, with the reasons given",
		Example: "  coswitch history -n 5    # the last five",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if n < 0 {
				return fmt.Errorf("--number takes 0 or more, not %d\nrun `coswitch history --number 20` for the last twenty", n)
			}
			file, err := os.Open(a.historyPath())
			if errors.Is(err, os.ErrNotExist) {
				fmt.Fprintln(a.stderr, "No switches yet.")
				return nil
			}
			if err != nil {
				return err
			}
			defer file.Close()
			all := slices.Collect(historyEntries(bufio.NewScanner(file)))
			if len(all) > n {
				all = all[len(all)-n:]
			}
			for i, e := range all { // the file has an address and a reason as they were typed
				all[i].Reason = plugins.HideInProse(e.Reason)
				for k, v := range e.Set {
					e.Set[k] = plugins.HidePasswords(k, v)
				}
			}
			if asJSON {
				return a.json(all)
			}
			for _, e := range all {
				line := fmt.Sprintf("%s  %-4s %s", e.At.Format("Jan 02 15:04"), e.Command, e.Context)
				for _, k := range sortedKeys(e.Set) {
					line += " " + k + "=" + e.Set[k]
				}
				if e.Reason != "" {
					line += "  reason: " + e.Reason
				}
				fmt.Fprintln(a.stdout, line)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON on stdout")
	cmd.Flags().IntVarP(&n, "number", "n", 20, "how many to show")
	return cmd
}
