package plugins

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// applied is what the script `mine` in the plugins folder, with this body, sets. Whatever the body or coswitch
// does, the script does nothing at the seventh level, nor from its 20th run on.
func applied(t *testing.T, body string) *Effect {
	t.Helper()
	dir, home := t.TempDir(), t.TempDir()
	runs := "'" + filepath.Join(home, "runs") + "'"
	stop := "#!/bin/sh\nDEPTH=$((${DEPTH:-0}+1)); export DEPTH\necho run >> " + runs +
		"\n[ $DEPTH -le 6 ] && [ $(grep -c . " + runs + ") -lt 20 ] || exit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "mine"), []byte(stop+body), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/usr/bin:/bin:"+os.Getenv("PATH"))
	out := &Effect{}
	for _, p := range FindUser(dir) {
		if p.Name() == "mine" {
			if err := p.Apply(&Input{Settings: map[string]string{"mine.value": "x"}}, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	return out
}

// `aws-vault exec NAME -- env` prints all the variables there are, coswitch's own among them.
func TestAPluginMayPrintItsWholeEnvironment(t *testing.T) {
	for _, kv := range os.Environ() { // the machine's own that no plugin may set: http_proxy, say
		if name, _, _ := strings.Cut(kv, "="); !IsVariable(name) {
			t.Setenv(name, "")
			os.Unsetenv(name)
		}
	}
	out := applied(t, "MINE=set exec env")
	if v := variable(out, "MINE"); v != "set" {
		t.Errorf("MINE = %q, want set", v)
	}
}

// A script may go as deep as it likes, by itself or through another program: it ends.
func TestAPluginThatGoesDeepIsNotStopped(t *testing.T) {
	const end = `[ "$1" = apply ] || exit 0
[ $DEPTH -eq 6 ] && sleep 1 && echo MINE=deep && exit
`
	for name, body := range map[string]string{
		"itself":          end + `"$0" apply; exit`,
		"through another": end + `sh -c '"$0" apply; exit' "$0"`,
		"make": `[ "$1" = apply ] || exit 0
printf 'all:\n\t@echo level >> levels; if [ $$(grep -c . levels) -lt 6 ]; then $(MAKE); else sleep 1; fi\n' > "$HOME/Makefile"
cd "$HOME" && make >/dev/null && echo MINE=deep`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := exec.LookPath("make"); err != nil && name == "make" {
				t.Skip("no make here")
			}
			if v := variable(applied(t, body), "MINE"); v != "deep" {
				t.Errorf("MINE = %q, want deep", v)
			}
		})
	}
}

// What a plugin left running may keep its output open for long. The plugin's number may be another's by then.
func TestNobodyLooksOnceThePluginHasEnded(t *testing.T) {
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan bool, 1)
	go func() { stopped <- endless(cmd, nil) }()
	select {
	case yes := <-stopped:
		if yes {
			t.Error("it stopped a plugin that had ended")
		}
	case <-time.After(5 * time.Second):
		t.Error("it still looks at a plugin that has ended")
	}
}

// What a stop finds late is the plugin's only when its environment says so.
func TestOnlyWhatACallStartedIsWithinIt(t *testing.T) {
	is := func(by int, asked string) string {
		return callVar + "=" + call{By: by, Deep: 1, Plugin: "p", Asked: asked}.variable()
	}
	own, ended := is(7, "check"), []int{20, 21}
	for name, c := range map[string]struct {
		env  []string
		want bool
	}{
		"of this call": {[]string{"A=b", own}, true},
		"of a call a coswitch ended with it made": {[]string{is(21, "describe")}, true},
		"of another call of this coswitch":        {[]string{is(7, "apply")}, false},
		"of another coswitch":                     {[]string{is(8, "check")}, false},
		"of none":                                 {[]string{"A=b"}, false},
		"not told":                                {nil, false},
		"of a call that is over":                  {[]string{callVar + "=" + call{Deep: 1}.variable()}, false},
		"not coswitch's":                          {[]string{callVar + "=1"}, false},
	} {
		if got := within(c.env, own, ended); got != c.want {
			t.Errorf("a program %s: %v, want %v", name, got, c.want)
		}
	}
}

func variable(out *Effect, name string) string {
	for _, v := range out.Vars {
		if v.Name == name && v.Value != nil {
			return *v.Value
		}
	}
	return ""
}
