package plugins

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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

// A wildcard matches no name that starts with a dot, a file's or a folder's: ssh skips the .DS_Store macOS
// leaves in a folder, and the copy must too, or ssh refuses it. A dot written in the pattern is followed.
func TestSSHWildcardsSkipHiddenFilesAsSSHDoes(t *testing.T) {
	for _, line := range []string{
		`Include conf.d/*`,
		`Include conf.d/?*`,
		`Include conf.d/[!x]*`,
		`Include conf.*/w*`,
		`Include */work`,
		`Include conf.d/work conf.d/*work`,
		`Include conf.d/.work*`,
		`Include conf.d/\.work-*`,
		`Include .old/*`,
	} {
		t.Run(line, func(t *testing.T) {
			h := newSSHHome(t)
			host := func(name string) string { return "Host work\n  HostName " + name + ".example\n  IdentityFile ~/key\n" }
			h.write(h.path("conf.d/.DS_Store"), "\x00\x00\x00\x01Bud1\x00\x10\n\x0cBud1\x00\xff\xfe\n")
			h.write(h.path(".DS_Store"), "\x00\x00\x00\x01Bud1\x00\n")
			h.write(h.path(".old/work"), host("old"))
			h.write(h.path("conf.d/.work-before"), host("before")) // sorts first, so it would win
			h.write(h.path("conf.d/work"), host("real"))
			want := "real"
			switch {
			case strings.Contains(line, "work*"), strings.Contains(line, "work-*"):
				want = "before"
			case strings.Contains(line, ".old"):
				want = "old"
			}
			h.write(h.path("config"), line+"\n")
			if notes := h.copyConfig(); len(notes) != 0 {
				t.Errorf("told %q, want nothing", notes)
			}
			h.same("work", want+".example")
		})
	}
}

// A path is followed as it is written: ./ and ../, before a wildcard and after one, through a link too,
// and in the order glob(3) reads what it matches.
func TestSSHFollowsAnIncludePathAsItIsWritten(t *testing.T) {
	host := func(name string) string { return "Host work\n  HostName " + name + ".example\n  IdentityFile ~/key\n" }
	for _, line := range []string{
		`Include ./conf.d/work`,
		`Include ./conf.d/*`,
		`Include ../dotfiles/ssh/work`,
		`Include ../dotfiles/ssh/*`,
		`Include ~/.ssh/../dotfiles/ssh/work`,
		`Include ~/./.ssh/conf.d/w*`,
		`Include conf.d/../conf.d/work`,
		`Include conf.*/../conf.d/work`,
		`Include conf.*/./work`,
		`Include conf.*//work`,
		`Include c\onf.d/../conf.d/work`,
		`Include conf.d\/work`,
	} {
		t.Run(line, func(t *testing.T) {
			h := newSSHHome(t)
			h.write(h.path("conf.d/work"), host("real"))
			h.write(h.path("../dotfiles/ssh/work"), host("real"))
			h.write(h.path("config"), line+"\n")
			if notes := h.copyConfig(); len(notes) != 0 {
				t.Errorf("told %q, want nothing", notes)
			}
			h.same("work", "real.example")
		})
	}

	// ~/.ssh kept with the other dotfiles: ../ is the folder beside where it really is.
	t.Run("linked", func(t *testing.T) {
		h := newSSHHome(t)
		real := filepath.Join(h.home, "dot", "files", "ssh")
		if err := os.MkdirAll(real, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(real, filepath.Join(h.home, ".ssh")); err != nil {
			t.Fatal(err)
		}
		h.write(filepath.Join(h.home, "dot", "files", "shared", "work"), host("real"))
		h.write(h.path("config"), "Include ../shared/*\n")
		h.copyConfig()
		h.same("work", "real.example")
	})

	// glob(3) sorts whole paths, so a-b/work is read before a/work, and the first value wins.
	t.Run("order", func(t *testing.T) {
		h := newSSHHome(t)
		h.write(h.path("a/work"), host("second"))
		h.write(h.path("a-b/work"), host("first"))
		h.write(h.path("config"), "Include a*/work\n")
		h.copyConfig()
		h.same("work", "first.example")
	})

	// A wildcard that takes . or .. as well is left for ssh.
	t.Run("dots", func(t *testing.T) {
		h := newSSHHome(t)
		h.write(h.path("work"), host("real"))
		h.write(h.path("config"), ownKey+"Include .*/.ssh/work\n")
		if notes := h.copyConfig(); len(notes) != 1 || !strings.Contains(notes[0], "line 2") {
			t.Errorf("told %q, want one note", notes)
		}
	})
}

// ssh reads 16 includes inside one another and refuses the 17th. A config that includes itself several
// times gets there by 3^17 ways: coswitch stops at the first, as ssh does, and says why in one line.
func TestSSHStopsWhereSSHStopsIncluding(t *testing.T) {
	chain := func(h sshHome, includes int) {
		for i := range includes {
			h.write(h.path(fmt.Sprintf("f%d", i)), fmt.Sprintf("Include f%d\n", i+1))
		}
		h.write(h.path(fmt.Sprintf("f%d", includes)), "Host work\n  HostName end.example\n  IdentityFile ~/key\n")
		h.write(h.path("config"), "Include f1\n")
	}
	refused := func(h sshHome) bool {
		out, _ := exec.Command(h.ssh, "-F", h.path("config"), "-G", "work").CombinedOutput()
		return strings.Contains(string(out), "Too many recursive configuration includes")
	}
	t.Run("16 deep is read", func(t *testing.T) {
		h := newSSHHome(t)
		chain(h, 16)
		if notes := h.copyConfig(); len(notes) != 0 || refused(h) {
			t.Fatalf("told %q; ssh refused: %v", notes, refused(h))
		}
		h.same("work", "end.example")
	})
	for name, write := range map[string]func(sshHome){
		"17 deep":        func(h sshHome) { chain(h, 17) },
		"itself 3 times": func(h sshHome) { h.write(h.path("config"), strings.Repeat("Include config\n", 3)) },
		"under a Match": func(h sshHome) {
			h.write(h.path("config"), "Match host nobody\n"+strings.Repeat("  Include config\n", 3))
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newSSHHome(t)
			write(h)
			if !refused(h) {
				t.Fatal("this ssh reads it")
			}
			start := time.Now()
			command, copies, notes := sshCommand(h.in, filepath.Join(h.home, "key"))
			if took := time.Since(start); took > 5*time.Second {
				t.Errorf("took %s", took)
			}
			if len(notes) != 1 || notes[0] != "ssh refuses ~/.ssh/config: too many recursive includes" {
				t.Errorf("told %q", notes)
			}
			// No copy: ssh reads the config itself and refuses it, rather than half of it.
			if len(copies) != 0 || strings.Contains(command, "-F ") {
				t.Errorf("command %q with %d copies", command, len(copies))
			}
		})
	}
}

// The note names the config ssh was given, whichever of the included files is one too deep.
func TestSSHNamesTheConfigThatIncludesTooDeep(t *testing.T) {
	h := newSSHHome(t)
	loop := "/etc/../.." + h.path("loop") // the same file, by a path that starts in /etc
	h.write(h.path("loop"), "Include "+loop+"\n")
	h.write(h.path("config"), "Include "+loop+"\n")
	if notes := h.copyConfig(); len(notes) != 1 || notes[0] != "ssh refuses ~/.ssh/config: too many recursive includes" {
		t.Errorf("told %q", notes)
	}
}
