package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBashSourceCheckIgnoresNonSourcingText(t *testing.T) {
	for _, text := range []string{
		`# source ~/.bashrc`,
		`echo 'source ~/.bashrc'`,
		`later() { source ~/.bashrc; }`,
		`( source ~/.bashrc )`,
		`source ~/.bashrc &`,
	} {
		t.Run(text, func(t *testing.T) {
			home := t.TempDir()
			if err := os.WriteFile(filepath.Join(home, ".bash_profile"), []byte(text+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if (&app{home: home}).bashSourcesRC() {
				t.Fatal("non-sourcing text suppressed the warning")
			}
		})
	}
}

func TestShellInitRecognitionDoesNotExecuteCommands(t *testing.T) {
	sentinel := filepath.Join(t.TempDir(), "must-not-exist")
	for _, line := range []string{
		`echo 'eval "$(coswitch init zsh)"'`,
		`# eval "$(coswitch init zsh)"`,
		`echo 'source <(coswitch init zsh)'`,
		`source >(coswitch init zsh)`,
		`source <(coswitch init bash)`,
		`source <(touch ` + sentinel + `; coswitch init zsh)`,
		`eval "$(/opt/bin/other init zsh)"`,
		`eval "$(coswitch init bash)"`,
		`eval "$($(touch ` + sentinel + `)coswitch init zsh)"`,
	} {
		if isShellInitLine(line, "zsh", "") {
			t.Fatalf("recognized unrelated command: %s", line)
		}
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatal("recognition executed shell code")
	}
}

func TestShellInitRecognitionAcceptsALineGuardedByALookup(t *testing.T) {
	for _, line := range []string{
		`[ -x "$(command -v coswitch)" ] && eval "$(coswitch init zsh)"`,
		`command -v coswitch >/dev/null 2>&1 && eval "$(coswitch init zsh)"`,
		`type coswitch &>/dev/null && source <(coswitch init zsh)`,
		`(( $+commands[coswitch] )) && eval "$(coswitch init zsh)"`,
	} {
		if !isShellInitLine(line, "zsh", "") {
			t.Errorf("did not recognize: %s", line)
		}
	}
	sentinel := filepath.Join(t.TempDir(), "must-not-exist")
	for _, line := range []string{
		`echo hi && eval "$(coswitch init zsh)"`,
		`[ -r ~/.zshrc ] && eval "$(coswitch init zsh)"`,
		`command -v coswitch || eval "$(coswitch init zsh)"`,
		`command -v coswitch; eval "$(coswitch init bash)"`,
		`command -v coswitch && echo 'eval "$(coswitch init zsh)"'`,
		`$(touch ` + sentinel + `) && eval "$(coswitch init zsh)"`,
	} {
		if isShellInitLine(line, "zsh", "") {
			t.Errorf("recognized: %s", line)
		}
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatal("recognition executed shell code")
	}
}
