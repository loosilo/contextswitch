package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// The setting a value came from decides, so an ordinary profile is shown when a secret has the same text.
func TestHereShowsAnOrdinaryProfileThatEqualsASecret(t *testing.T) {
	w := newHereWorld(t)
	w.env["SOME_TOKEN"] = "payments-staging"
	w.a.cfg.Contexts["checkout-staging"].Settings["aws.region"] = "${SOME_TOKEN}"
	w.switchTo(terminal.Frame{Context: "checkout-staging"})
	lanes := w.a.hereTerminal().Lanes
	for _, label := range []string{"AWS", "kubectl"} {
		if got := lane(t, lanes, label).Value; got != "payments-staging" {
			t.Errorf("%s = %q, want payments-staging", label, got)
		}
	}
	if got := lane(t, lanes, "AWS").Role; got != "Developer" {
		t.Errorf("AWS role = %q, want Developer", got)
	}
}

// A folder of PATH is as secret as the setting that put it there, also once the terminal leaves it.
func TestPathMasksAFolderThatRefersToASecret(t *testing.T) {
	w := newHereWorld(t)
	out := w.a.stderr.(*bytes.Buffer)
	bin := filepath.Join(w.a.home, "zz-venv", "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "activate"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.env["PATH"], w.env["VENV_TOKEN"] = "/usr/bin", "zz-venv"
	w.a.cfg.Contexts["docs"].Settings["venv.path"] = "~/${VENV_TOKEN}"
	frame := terminal.Frame{Context: "docs"}
	for _, asJSON := range []bool{false, true} {
		if err := w.a.showContext(frame, asJSON); err != nil {
			t.Fatal(err)
		}
	}
	w.switchTo(frame)
	if !strings.Contains(w.env["PATH"], bin) {
		t.Fatalf("PATH = %q", w.env["PATH"])
	}
	if err := w.a.showTerminal(false, true); err != nil {
		t.Fatal(err)
	}
	if err := w.a.showContext(terminal.Frame{Context: "checkout-staging"}, true); err != nil {
		t.Fatal(err)
	}
	w.a.printChanges(&plan{}, w.a.state.Copy().Apply(nil, nil, w.a.lookup), nil)
	got := out.String()
	if strings.Contains(got, "zz-venv") || !strings.Contains(got, "PATH -"+mask) || !strings.Contains(got, "PATH="+mask+":/usr/bin") {
		t.Errorf("PATH is shown as:\n%s", got)
	}
}

// $${ is a literal ${, so what follows it can still be a reference.
func TestAReferenceAfterAnEscapedOneIsSecret(t *testing.T) {
	w := newHereWorld(t)
	for _, raw := range []string{
		"zz-pass$${x@db/${env.API_TOKEN}",
		"zz-pass$${${env.API_TOKEN}",
		"zz-pass${x ${env.API_TOKEN}",
		"zz-pass/${env.API_TOKEN",
	} {
		s := config.Settings{"env.CONN_URL": raw, "env.API_TOKEN": "t"}
		if got := w.a.shown(s, "env.CONN_URL"); got != mask {
			t.Errorf("%s is shown as %s", raw, got)
		}
	}
	plain := "plain$${env.API_TOKEN}"
	if got := w.a.shown(config.Settings{"env.CONN_URL": plain}, "env.CONN_URL"); got != plain {
		t.Errorf("a literal ${ hid an ordinary value: %s", got)
	}
}

// A value typed where a name belongs is repeated by an error, whole or cut at its first dot or =.
func TestAnErrorMasksASecretTypedOnItsOwn(t *testing.T) {
	w := newHereWorld(t)
	arg := "app:zz-pass@${env.HOSTNAME_X}/db?t=${env.API_TOKEN}"
	for _, message := range []string{
		"no context \"" + arg + "\"",
		"coswitch lane aws " + terminal.Quote(arg),
		"\"app:zz-pass@${env.HOSTNAME_X}/db?t\" is not a setting",
		"no plugin \"app:zz-pass@${env\"",
	} {
		if got := w.a.redact(message, []string{arg}); strings.Contains(got, "zz-pass") {
			t.Errorf("%s", got)
		}
	}
	if got := w.a.redact("no context \"db.example\"", []string{"db.example"}); got != "no context \"db.example\"" {
		t.Errorf("an ordinary argument is hidden: %s", got)
	}
}
