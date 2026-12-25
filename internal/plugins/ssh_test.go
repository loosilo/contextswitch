package plugins

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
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
	if _, copies, _ := sshCommand(in, "/k"); len(copies) > 0 && !strings.Contains(string(copies[len(copies)-1].Data), "User git") {
		t.Errorf("copied without its lines: %s", copies[len(copies)-1].Data)
	}

	write(dot+"/config", strings.Join([]string{"# mine", "Include \"on call/*\" # ours", "IdentityFile ~/.ssh/everywhere", "Host git.work.example", "  HostName real.example",
		"  IdentityFile ~/.ssh/personal", "  Include work/*", "  Port 2200", "Match originalhost never.example", "  Include vpn.conf",
		"Host behind", "  ProxyJump ada@bastion:2222", "Host far", "  ProxyJump one,two # office", "Host bastion", "  IdentityFile ~/.ssh/bastion", "Host plain", "  User me", ""}, "\n"))
	write(dot+"/work/one", "User worker\nIdentityFile=~/.ssh/other\n")
	write(dot+"/on call/x", "Host pager\n  Port 2201\n  IdentityFile ~/.ssh/pager\n")
	write(dot+"/vpn.conf", "Host git.corp\n  HostName 10.9.9.9\n  ProxyCommand nc %h %p\n  IdentityFile ~/.ssh/vpn\n")

	cmd, copies, _ := sshCommand(in, "/home/a b/key")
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

// sshHome is a made-up home: files are written under its .ssh, and ssh is asked what it makes of the
// person's config and of the copy coswitch writes from it.
type sshHome struct {
	t         *testing.T
	ssh, home string
	in        *Input
}

func newSSHHome(t *testing.T) sshHome {
	ssh, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("no ssh")
	}
	// Not t.TempDir(), which puts the test's name in the path: a newer ssh expands ${ and % in one.
	home, err := os.MkdirTemp("", "sshhome")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home) // where ssh looks for a relative Include
	h := sshHome{t, ssh, home, input(World{Home: home, StateDir: filepath.Join(home, "st ate")}, nil)}
	h.write(h.path("../key"), "no key\n") // ssh drops an -i file that is not there
	return h
}

func (h sshHome) path(name string) string { return filepath.Join(h.home, ".ssh", name) }

func (h sshHome) write(path, text string) {
	h.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

// copyConfig writes the copy and says what was told on the way.
func (h sshHome) copyConfig() (notes []string) {
	h.t.Helper()
	_, copies, notes := sshCommand(h.in, filepath.Join(h.home, "key"))
	for _, f := range copies {
		h.write(f.Path, string(f.Data))
	}
	return notes
}

// asked is what `ssh -G` says for host with a config: its HostName, User and Port, and the keys it offers.
func (h sshHome) asked(config, host string) (where string, keys []string) {
	h.t.Helper()
	key := filepath.Join(h.home, "key")
	out, err := exec.Command(h.ssh, "-F", config, "-i", key, "-o", "IdentitiesOnly=yes", "-G", host).CombinedOutput()
	if err != nil {
		h.t.Fatalf("ssh -F %s -G %s: %v\n%s", config, host, err, out)
	}
	for _, line := range strings.Split(string(out), "\n") {
		name, value, _ := strings.Cut(line, " ")
		switch name {
		case "hostname", "user", "port":
			where += name + "=" + value + " "
		case "identityfile":
			keys = append(keys, value)
		}
	}
	return where, keys
}

// same checks that the copy sends host where the person's config does, with the context's key alone.
func (h sshHome) same(host, wantHostName string) {
	h.t.Helper()
	original, _ := h.asked(h.path("config"), host)
	copied, keys := h.asked(h.in.TerminalFile("ssh", "conf"), host)
	if !strings.Contains(original, "hostname="+wantHostName+" ") {
		h.t.Fatalf("ssh reads the config itself as %s, want hostname %s: the test is wrong", original, wantHostName)
	}
	if copied != original {
		h.t.Errorf("%s: the copy gives %s, the config %s", host, copied, original)
	}
	if !slices.Equal(keys, []string{filepath.Join(h.home, "key")}) {
		h.t.Errorf("%s: the copy offers %q, want the context's key alone", host, keys)
	}
}

const ownKey = "IdentityFile ~/key\n" // a key named by the person, so that a copy is made

// Every way of writing an Include that ssh takes is followed, and the keys in what it names are left out.
func TestSSHFollowsAnIncludeAsSSHReadsIt(t *testing.T) {
	included := "Host work\n  HostName real.example\n  User worker\n  Port 2200\n  IdentityFile ~/key\n"
	for _, c := range []struct{ line, file string }{
		{`Include 'work/one'`, "work/one"},
		{`Include 'on call/one'`, "on call/one"},
		{`Include on\ call/one`, "on call/one"},
		{`Include on" "call/one`, "on call/one"},
		{`Include wo'r'k/one`, "work/one"},
		{`Include="on call/one"`, "on call/one"},
		{`"Include" 'work/one'`, "work/one"},
		{`Include work/one # ${HOME} and 100% of it`, "work/one"},
		{`Include work/one # it's "open`, "work/one"},
		{`Include work/a$b`, "work/a$b"}, // only ${ is a variable to ssh
		{`Include '~/.ssh/work/one'`, "work/one"},
		{`Include 'work/#1'`, "work/#1"},
		{`Include work/o\ne`, `work/one`}, // glob's own escape
		{`Include 'work/q"u'`, `work/q"u`},
		{`Include "work/it's"`, `work/it's`},
		{`Include 'work/s\*r'`, `work/s*r`},
		{`Include 'work/b\\\\s'`, `work/b\s`},
		{`Include work/a\[1]`, `work/a[1]`},
		{`Include work/n[!2]`, `work/n1`},
		{`Include work/n[[:digit:]]`, `work/n1`},
	} {
		t.Run(c.line, func(t *testing.T) {
			h := newSSHHome(t)
			h.write(h.path(c.file), included)
			h.write(h.path("config"), c.line+"\n")
			// With no key named outside, the copy is still made: the Include has one.
			notes := h.copyConfig()
			if strings.Contains(c.line, "[[:") { // Go cannot match it, so it is left and told
				if len(notes) != 1 {
					t.Errorf("told %q, want one note", notes)
				}
				return
			}
			if len(notes) != 0 {
				t.Errorf("told %q, want nothing", notes)
			}
			h.same("work", "real.example")
		})
	}
}

// What cannot be followed stays as it was written, and is told by file and line.
func TestSSHTellsAnIncludeItCannotFollow(t *testing.T) {
	for _, c := range []struct{ line, file string }{
		{`Include ${DIR}/one`, "${DIR}/one"},
		{`Include '%d/one'`, "%d/one"},
		{`Include wo[rk`, "wo[rk"},
		{`Include 'wo[^x]k/one'`, "woxk/one"}, // glibc negates with ^, macOS takes it as itself
		{`Include 'wo[x^]k/one'`, "woxk/one"},
		{`Include wo[[:alpha:]]k`, "wo[[:alpha:]]k"},
		{`Include ~no-such-person/one`, ""},
	} {
		t.Run(c.line, func(t *testing.T) {
			h := newSSHHome(t)
			t.Setenv("DIR", "none") // a newer ssh than some expands it, and refuses one that is unset
			if c.file != "" {
				h.write(h.path(c.file), "Host other\n  User o\n")
			}
			h.write(h.path("plain"), "Host work\n  HostName real.example\n")
			h.write(h.path("config"), "# mine\n"+c.line+"\nInclude 'plain'\n"+ownKey)
			notes := h.copyConfig()
			if len(notes) != 1 || !strings.Contains(notes[0], "~/.ssh/config line 2") || strings.Contains(notes[0], "\n") {
				t.Errorf("told %q, want one line naming ~/.ssh/config line 2", notes)
			}
			conf, _ := os.ReadFile(h.in.TerminalFile("ssh", "conf"))
			if !strings.Contains(string(conf), "Include ") || strings.Count(string(conf), "Include ") < 3 {
				t.Errorf("the line was dropped from the copy:\n%s", conf)
			}
			h.same("work", "real.example")
		})
	}

	// One file of a line that cannot be followed leaves the others followed.
	h := newSSHHome(t)
	t.Setenv("NOWHERE", "none")
	h.write(h.path("plain"), "Host work\n  HostName real.example\n  IdentityFile ~/key\n")
	h.write(h.path("config"), "Include ${NOWHERE}/x plain\n")
	if notes := h.copyConfig(); len(notes) != 1 {
		t.Errorf("told %q, want one note", notes)
	}
	h.same("work", "real.example")

	// A quote left open is refused by ssh itself; the line stays, so that ssh says so.
	h = newSSHHome(t)
	h.write(h.path("config"), ownKey+"Include 'open\n")
	notes := h.copyConfig()
	conf, _ := os.ReadFile(h.in.TerminalFile("ssh", "conf"))
	if len(notes) != 1 || !strings.Contains(notes[0], "line 2") || !strings.Contains(string(conf), "Include 'open") {
		t.Errorf("told %q, copy:\n%s", notes, conf)
	}
}

// A newer ssh expands % and ${ wherever an Include has them, so a file with one in its name cannot be
// named in the copy: the line stays as it was.
func TestSSHLeavesALineThatMatchesAFileItCannotName(t *testing.T) {
	for _, name := range []string{"100%", "a${b}"} {
		h := newSSHHome(t)
		h.write(h.path("work/"+name), "Host work\n  HostName real.example\n")
		h.write(h.path("config"), ownKey+"Include work/*\n")
		notes := h.copyConfig()
		conf, _ := os.ReadFile(h.in.TerminalFile("ssh", "conf"))
		if len(notes) != 1 || !strings.Contains(notes[0], "line 2") || !strings.Contains(string(conf), `Include "work/*"`) {
			t.Errorf("%s: told %q, copy:\n%s", name, notes, conf)
		}
		if where, _ := h.asked(h.in.TerminalFile("ssh", "conf"), "work"); !strings.Contains(where, "hostname=real.example ") {
			t.Errorf("%s: the copy gives %s", name, where)
		}
	}
}

// The note is one line in an 80 column terminal ("  note: " before it), however long the file's path, and
// still says which file and line.
func TestSSHNoteStaysOnOneLine(t *testing.T) {
	for _, dir := range []string{"conf.d", "clients/acme-corporation/production/bastions", strings.Repeat("very-", 30) + "deep", "客户/" + strings.Repeat("配置", 30)} {
		for _, line := range []string{"Include ${NOWHERE}/x", "Include 'open"} {
			h := newSSHHome(t)
			t.Setenv("NOWHERE", "none")
			h.write(h.path(dir+"/work.conf"), line+"\n")
			h.write(h.path("config"), ownKey+"Include '"+dir+"/work.conf'\n")
			notes := h.copyConfig()
			if len(notes) != 1 || ansi.StringWidth(notes[0]) > 72 || !strings.Contains(notes[0], "/work.conf line 1") {
				t.Errorf("%s in %s: told %q (%d wide)", line, dir, notes, ansi.StringWidth(strings.Join(notes, "")))
			}
		}
	}
}
