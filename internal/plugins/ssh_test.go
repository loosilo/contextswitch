package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSSHLeavesOutOnlyTheKeysItsConfigNames(t *testing.T) {
	home := t.TempDir()
	write := func(name, text string) {
		p := filepath.Join(home, ".ssh", name)
		os.MkdirAll(filepath.Dir(p), 0o700)
		os.WriteFile(p, []byte(text), 0o600)
	}
	in := input(World{Home: home, StateDir: filepath.Join(home, "state")}, nil)

	write("config", "Host *\n  User git\n")
	if cmd, copied := sshCommand(in, "/k"); copied != nil || strings.Contains(cmd, "-F") {
		if _, err := os.Stat("/etc/ssh/ssh_config"); err == nil && copied != nil && !strings.Contains(string(copied.Data), "User git") {
			t.Errorf("a config that names no key was copied: %s", cmd)
		}
	}

	write("work/one", "Host inner\n  Port 2222\n  IdentityFile=~/.ssh/other\n")
	write("config", "# mine\nHost git.work.example\n  HostName real.example\n  IdentityFile ~/.ssh/personal\n  Include work/*\n  User git\n")
	cmd, copied := sshCommand(in, "/home/a b/key")
	if copied == nil || !strings.HasPrefix(cmd, "ssh -F ") || !strings.HasSuffix(cmd, "-i '/home/a b/key' -o IdentitiesOnly=yes") {
		t.Fatalf("command %q", cmd)
	}
	got := string(copied.Data)
	if strings.Contains(strings.ToLower(got), "identityfile") {
		t.Errorf("a key was kept:\n%s", got)
	}
	// what follows an Include is in the Host block the Include was in, not in the one it ended with
	want := "Host git.work.example\n  HostName real.example\nHost inner\n  Port 2222\n\nHost git.work.example\n  User git\n"
	if squeezed := strings.ReplaceAll(got, "\n\n", "\n"); !strings.Contains(squeezed, strings.ReplaceAll(want, "\n\n", "\n")) {
		t.Errorf("the rest changed:\n%s", got)
	}
}
