package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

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
	set := map[string]string{}
	for k, v := range f.Set {
		set[k] = shownSetting(k, v)
	}
	b, _ := json.Marshal(historyEntry{time.Now(), command, f.Context, set, f.Reason, terminalID()})
	_ = os.MkdirAll(a.world.StateDir, 0o700)
	if file, err := os.OpenFile(a.historyPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		file.Write(append(b, '\n'))
		file.Close()
	}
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
			file, err := os.Open(a.historyPath())
			if errors.Is(err, os.ErrNotExist) {
				fmt.Fprintln(a.stderr, "No switches yet.")
				return nil
			}
			if err != nil {
				return err
			}
			defer file.Close()
			var all []historyEntry
			sc := bufio.NewScanner(file)
			for sc.Scan() {
				var e historyEntry
				if json.Unmarshal(sc.Bytes(), &e) == nil {
					all = append(all, e)
				}
			}
			if len(all) > n {
				all = all[len(all)-n:]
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
