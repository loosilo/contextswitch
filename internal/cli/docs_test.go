package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
)

var (
	fence   = regexp.MustCompile("(?ms)^```(\\w+)\n(.*?)^```")
	command = regexp.MustCompile("(?m)(?:^|`)coswitch((?: [a-z][a-z-]*| --?[a-z][a-z-]*)*)")
	added   = regexp.MustCompile(`(?m)^\$ coswitch plugin new ([a-z-]+) --sets ([A-Z_]+)$`)
	prompt  = regexp.MustCompile(`(?m)^\$ (.*)$`)
	link    = regexp.MustCompile(`(?:\]\(|(?:src|srcset|href)=")([^)"]+)`)
)

// What the README, the docs and the examples tell people to type or write has to work.
func TestDocsAreTrue(t *testing.T) {
	root := filepath.Join("..", "..")
	pages, _ := filepath.Glob(filepath.Join(root, "docs", "*.md"))
	examples, _ := filepath.Glob(filepath.Join(root, "examples", "*"))
	pages = append(append(pages, examples...), filepath.Join(root, "README.md"))
	if len(pages) < 12 {
		t.Fatalf("found only %v", pages)
	}
	for _, page := range pages {
		b, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(page, ".yaml") {
			docContexts(t, page, string(b))
			continue
		}
		text, tools := string(b), []plugins.Plugin{}
		for _, m := range fence.FindAllStringSubmatch(text, -1) {
			if m[1] == "yaml" && strings.HasPrefix(m[2], "about:") {
				tool, err := plugins.ParseTool("sentry", []byte(m[2]))
				if err != nil {
					t.Errorf("%s: %v in:\n%s", page, err, m[2])
					continue
				}
				tools = append(tools, tool)
			}
		}
		// A tool the page adds with one command is one its contexts can name.
		for _, m := range added.FindAllStringSubmatch(text, -1) {
			tool, err := plugins.ParseTool(m[1], []byte("sets: "+m[2]+"\n"))
			if err != nil {
				t.Errorf("%s: %v in: %s", page, err, m[0])
				continue
			}
			tools = append(tools, tool)
		}
		for _, m := range fence.FindAllStringSubmatch(text, -1) {
			if m[1] == "yaml" && !strings.HasPrefix(m[2], "about:") {
				docContexts(t, page, m[2], tools...)
			}
		}
		// In a console block a command stands after "$ ", and the rest is what it printed.
		typed := fence.ReplaceAllStringFunc(text, func(block string) string {
			if !strings.HasPrefix(block, "```console\n") {
				return block
			}
			lines := ""
			for _, m := range prompt.FindAllStringSubmatch(block, -1) {
				lines += m[1] + "\n"
			}
			return lines
		})
		for _, m := range command.FindAllStringSubmatch(typed, -1) {
			docCommand(t, page, strings.Fields(m[1]))
		}
		for _, m := range link.FindAllStringSubmatch(text, -1) {
			to, _, _ := strings.Cut(m[1], "#")
			if to == "" || strings.Contains(to, "://") {
				continue
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(page), to)); err != nil {
				t.Errorf("%s: links to %s, which is not there", page, to)
			}
		}
	}
}

// docContexts loads contexts as written on a page; a piece of one gets what it leaves out.
func docContexts(t *testing.T, page, text string, tools ...plugins.Plugin) {
	t.Helper()
	switch {
	case strings.HasPrefix(text, "    "):
		text = "contexts:\n  piece:\n" + text
	case strings.HasPrefix(text, "  "):
		text = "contexts:\n" + text
	}
	if parent := regexp.MustCompile(`(?m)^    extends: (\S+)`).FindStringSubmatch(text); parent != nil && !strings.Contains(text, "\n  "+parent[1]+":") {
		text += "\n  " + parent[1] + ": {}\n"
	}
	a := &app{reg: plugins.NewRegistry(tools)}
	a.nameParts()
	cfg, err := config.Parse(page, []byte(text))
	if err != nil {
		t.Errorf("%s: %v in:\n%s", page, err, text)
		return
	}
	for _, name := range cfg.Order {
		_, settings, err := cfg.Resolve(name)
		if err != nil {
			t.Errorf("%s: %s: %v", page, name, err)
		}
		for key := range settings {
			if _, err := a.reg.Resolve(key); err != nil {
				t.Errorf("%s: %s: %v", page, name, err)
			}
		}
	}
}

func docCommand(t *testing.T, page string, words []string) {
	t.Helper()
	a, _, _ := commandApp(t)
	cmd := a.commands()
	for _, word := range words {
		if strings.HasPrefix(word, "-") {
			cmd.InitDefaultHelpFlag()
			cmd.InitDefaultVersionFlag()
			name := strings.TrimLeft(word, "-")
			if cmd.Flags().Lookup(name) == nil && (len(name) != 1 || cmd.Flags().ShorthandLookup(name) == nil) && cmd.InheritedFlags().Lookup(name) == nil {
				if len(name) == 1 && cmd.InheritedFlags().ShorthandLookup(name) != nil {
					continue
				}
				t.Errorf("%s: %s has no %s", page, cmd.CommandPath(), word)
			}
			continue
		}
		if !cmd.HasSubCommands() {
			continue // an argument
		}
		next, _, err := cmd.Find([]string{word})
		if err != nil || next == cmd {
			t.Errorf("%s: %s has no command %s", page, cmd.CommandPath(), word)
			return
		}
		cmd = next
	}
}
