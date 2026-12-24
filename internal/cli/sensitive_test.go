package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/config"
)

// A mistyped argument is repeated in errors, quoted: no command may print its value that way.
func TestNoCommandPrintsAMistypedSecretArgument(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())
	if err := os.MkdirAll(config.Dir(home), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config.Dir(home), "config.yaml"), []byte("contexts: {dev: {}}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var commands [][]string
	app, err := newApp()
	if err != nil {
		t.Fatal(err)
	}
	root := app.commands()
	root.InitDefaultHelpCmd()
	commands = append(commands, nil)
	for _, c := range root.Commands() {
		commands = append(commands, []string{c.Name()})
		for _, sub := range c.Commands() {
			commands = append(commands, []string{c.Name(), sub.Name()})
		}
	}
	commands = append(commands, []string{"use", "dev"}, []string{"lane", "aws"}, []string{"take", "aws"}, []string{"secret", "set", "MESSAGE"})

	output, err := os.Create(filepath.Join(t.TempDir(), "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	stdin, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	oldIn, oldOut, oldErr := os.Stdin, os.Stdout, os.Stderr
	defer func() { os.Stdin, os.Stdout, os.Stderr = oldIn, oldOut, oldErr }()

	for _, arg := range []string{`a"TOKEN=zz-secret`, `a\TOKEN=zz-secret`, `a'TOKEN=zz-secret`, "a\tTOKEN=zz-secret", `TOKEN=zz-"secret`} {
		for _, command := range commands {
			args := append(append([]string{}, command...), arg)
			if err := output.Truncate(0); err != nil {
				t.Fatal(err)
			}
			if _, err := output.Seek(0, 0); err != nil {
				t.Fatal(err)
			}
			os.Stdin, os.Stdout, os.Stderr = stdin, output, output
			Main(args)
			os.Stdin, os.Stdout, os.Stderr = oldIn, oldOut, oldErr
			printed, err := os.ReadFile(output.Name())
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(printed), "zz-") {
				t.Errorf("coswitch %q printed the value:\n%s", args, printed)
			}
		}
	}
}
