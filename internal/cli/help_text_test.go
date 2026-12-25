package cli

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/loosilo/contextswitch/internal/plugins"
)

func TestEveryCommandHasOneExample(t *testing.T) {
	a, _, _ := commandApp(t)
	root := a.commands()
	root.InitDefaultHelpCmd()
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		if !c.Hidden {
			if e := strings.TrimSpace(c.Example); e == "" || strings.Contains(e, "\n") || !strings.HasPrefix(e, "coswitch") {
				t.Errorf("%s: want one example line, got %q", c.CommandPath(), c.Example)
			}
			for _, text := range []string{c.Short, c.Long, c.Example} {
				if stale := regexp.MustCompile(`(?i)\b(panel|picker|pairs?)\b`).FindString(text); stale != "" {
					t.Errorf("%s: help says %q", c.CommandPath(), stale)
				}
			}
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
}

// Help that runs past 80 columns breaks in the middle of a word.
func TestHelpFitsEightyColumns(t *testing.T) {
	a, _, _ := commandApp(t)
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		if c.Hidden {
			return
		}
		var out bytes.Buffer
		c.SetOut(&out)
		if err := c.Help(); err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(out.String(), "\n") {
			if utf8.RuneCountInString(line) > 80 {
				t.Errorf("%s --help: %d columns: %s", c.CommandPath(), utf8.RuneCountInString(line), line)
			}
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(a.commands())
}

func TestUsageErrorsSayWhatIsMissing(t *testing.T) {
	a, _, _ := commandApp(t)
	for args, want := range map[string]string{
		"lane aws":     "lane aws needs a value",
		"lane kubectl": "lane kubectl needs a value",
		"lane":         "needs a name",
		"take aws":     "`coswitch take --help`",
		"list extra":   "`coswitch list --help`",
		"use --bogus":  "`coswitch use --help`",
		"histroy":      "did you mean `coswitch history`",
	} {
		root := a.commands()
		root.SetArgs(strings.Fields(args))
		if err := root.Execute(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", args, err, want)
		}
	}
}

func TestAnEmptyValueHasOneName(t *testing.T) {
	a := &app{reg: plugins.NewRegistry(nil)}
	for key, want := range map[string]string{
		"kubernetes.context":   "none",
		"kubernetes.namespace": "default",
		"env.API_URL":          "not set",
	} {
		if got := a.word(key, "", map[string]string{key: ""}); got != want {
			t.Errorf("%s: %q, want %q", key, got, want)
		}
	}
	// no cluster is asked for by name: a context that names none leaves kubectl alone
	if got := a.word("kubernetes.context", "", nil); got != "not set" {
		t.Errorf("a kube context left out is %q", got)
	}
}
