package plugins

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// What ssh itself makes of the copy is what matters: each host is asked of both configs.
func TestSSHLeavesOutOnlyTheKeysItsConfigNames(t *testing.T) {
	ssh, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("no ssh")
	}
	home := t.TempDir()
	write := func(path, text string) string {
		os.MkdirAll(filepath.Dir(path), 0o700)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	in := input(World{Home: home, StateDir: filepath.Join(home, "st ate")}, nil)
	dot := filepath.Join(home, ".ssh")

	write(dot+"/config", "Host git.work.example\n  User git\n")
	if _, copies := sshCommand(in, "/k"); len(copies) > 0 && !strings.Contains(string(copies[len(copies)-1].Data), "User git") {
		t.Errorf("copied without its lines: %s", copies[len(copies)-1].Data)
	}

	write(dot+"/config", strings.Join([]string{"# mine", "Include \"on call/*\" # ours", "IdentityFile ~/.ssh/everywhere", "Host git.work.example", "  HostName real.example",
		"  IdentityFile ~/.ssh/personal", "  Include work/*", "  Port 2200", "Match originalhost never.example", "  Include vpn.conf",
		"Host behind", "  ProxyJump ada@bastion:2222", "Host far", "  ProxyJump one,two # office", "Host bastion", "  IdentityFile ~/.ssh/bastion", "Host plain", "  User me", ""}, "\n"))
	write(dot+"/work/one", "User worker\nIdentityFile=~/.ssh/other\n")
	write(dot+"/on call/x", "Host pager\n  Port 2201\n  IdentityFile ~/.ssh/pager\n")
	write(dot+"/vpn.conf", "Host git.corp\n  HostName 10.9.9.9\n  ProxyCommand nc %h %p\n  IdentityFile ~/.ssh/vpn\n")

	cmd, copies := sshCommand(in, "/home/a b/key")
	if len(copies) == 0 || !strings.HasPrefix(cmd, "ssh -F ") || !strings.HasSuffix(cmd, "-i '/home/a b/key' -o IdentitiesOnly=yes") {
		t.Fatalf("command %q", cmd)
	}
	for _, f := range copies {
		write(f.Path, string(f.Data))
		if strings.Contains(strings.ToLower(string(f.Data)), "identityfile") {
			t.Errorf("a key was kept in %s:\n%s", f.Path, f.Data)
		}
	}
	asked := func(host, key string) string {
		out, err := exec.Command(ssh, "-F", in.TerminalFile("ssh", "conf"), "-G", host).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", host, err, out)
		}
		for _, line := range strings.Split(string(out), "\n") {
			if v, ok := strings.CutPrefix(line, key+" "); ok {
				return v
			}
		}
		return ""
	}
	for _, c := range [][3]string{
		{"git.work.example", "hostname", "real.example"}, {"git.work.example", "user", "worker"}, {"git.work.example", "port", "2200"},
		{"git.corp", "hostname", "git.corp"}, {"git.corp", "proxycommand", ""}, // its lines hold only under a Match that is not met
		{"pager", "port", "2201"}, {"plain", "user", "me"}, {"plain", "port", "22"},
		{"behind", "proxycommand", "ssh -W '[%h]:%p' 'ssh://ada@bastion:2222'"}, {"far", "proxycommand", "ssh -J 'one' -W '[%h]:%p' 'two'"},
	} {
		if got := asked(c[0], c[1]); strings.ReplaceAll(got, "'", "") != strings.ReplaceAll(c[2], "'", "") {
			t.Errorf("%s of %s is %q, want %q", c[1], c[0], got, c[2])
		}
	}
}
