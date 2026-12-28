package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/loosilo/contextswitch/internal/ui"
)

// countedSecrets counts how often the keychain is asked for a value.
type countedSecrets struct {
	memorySecrets
	asked *int
}

func (s countedSecrets) Get(item string) (string, error) {
	*s.asked++
	return s.memorySecrets.Get(item)
}

const keptContext = `contexts:
  client:
    env:
      DATABASE_URL: postgres://app:${DB_PASSWORD}@db.example/app
      SLOT: saturday
    secrets:
      DB_PASSWORD: client/DB_PASSWORD
`

// keptWorld is a terminal switched to a context with a password in the keychain.
func keptWorld(t *testing.T) (w *hereWorld, store memorySecrets, asked *int) {
	t.Helper()
	w = newHereWorld(t)
	w.reconfigure(keptContext)
	store, asked = memorySecrets{"client/DB_PASSWORD": "zz-first"}, new(int)
	w.a.world.Secrets = func() (plugins.SecretStore, error) { return countedSecrets{store, asked}, nil }
	frame := terminal.Frame{Context: "client"}
	p, err := w.a.planHere(frame)
	if err != nil {
		t.Fatal(err)
	}
	w.switchTo(frame)
	w.a.recordSettings(p)
	return w, store, asked
}

// shownBy is what `coswitch show` prints, and how often it asked the keychain.
func shownBy(t *testing.T, w *hereWorld, asked *int) (string, int) {
	t.Helper()
	out := &bytes.Buffer{}
	w.a.stderr, *asked = out, 0
	if err := w.a.showTerminal(false, true); err != nil {
		t.Fatal(err)
	}
	return out.String(), *asked
}

func TestAPasswordChangedInTheKeychainIsNotShownAsTheTerminals(t *testing.T) {
	w, store, asked := keptWorld(t)
	before, upToDate := shownBy(t, w, asked)
	if strings.Contains(before, "keychain now has another") || strings.Contains(before, "To update") {
		t.Fatalf("nothing changed yet:\n%s", before)
	}

	store["client/DB_PASSWORD"] = "zz-second"
	after, again := shownBy(t, w, asked)
	for _, want := range []string{"DB_PASSWORD", "DATABASE_URL", "keychain now has another", "To update: coswitch use client"} {
		if !strings.Contains(after, want) {
			t.Errorf("want %q in:\n%s", want, after)
		}
	}
	if strings.Contains(before+after, "zz-") {
		t.Errorf("a password is shown:\n%s%s", before, after)
	}
	if again != upToDate {
		t.Errorf("the keychain was asked %d times, %d when up to date", again, upToDate)
	}
	shown := map[string]string{"DB_PASSWORD": mask, "DATABASE_URL": "postgres://app:" + mask + "@db.example/app"}
	for _, l := range w.a.hereTerminal().Lanes {
		if want, changed := shown[l.Label]; changed && (l.Check || !l.Off || l.Value != want) {
			t.Errorf("%s: %+v", l.Label, l)
		}
	}
}

func TestAnAddressChangedInTheContextIsNotBlamedOnTheKeychain(t *testing.T) {
	w, _, asked := keptWorld(t)
	w.reconfigure(strings.Replace(keptContext, "@db.example", "@db2.example", 1))
	said, _ := shownBy(t, w, asked)
	if !strings.Contains(said, "context now says postgres://app:"+mask+"@db2.example/app") || strings.Contains(said, "keychain now has another") || strings.Contains(said, "zz-") {
		t.Errorf("the address changed:\n%s", said)
	}
}

// The cloud account and the cluster are read from the terminal like a variable: edited in the context, they
// are what the terminal still has, with what the context says now.
func TestAnAccountAndAClusterChangedInTheContextAreNotTicked(t *testing.T) {
	w := newHereWorld(t)
	frame := terminal.Frame{Context: "checkout-staging"}
	p, err := w.a.planHere(frame)
	if err != nil {
		t.Fatal(err)
	}
	w.switchTo(frame)
	w.a.recordSettings(p)
	w.reconfigure(strings.Replace(hereConfig, `    aws: {profile: payments-staging/Developer}
    kubernetes: {context: payments-staging, namespace: checkout}`, `    aws: {profile: payments-prod/ReadOnly}
    kubernetes: {context: payments-staging, namespace: billing}`, 1))
	got := w.a.hereTerminal()
	for _, want := range []ui.HereLane{
		{Label: "AWS", Value: "payments-staging", Role: "Developer", Off: true, Note: "context now says payments-prod  ReadOnly"},
		{Label: "namespace", Value: "checkout", Off: true, Note: "context now says billing"},
		{Label: "kubectl", Value: "payments-staging", Check: true},
	} {
		if l := lane(t, got.Lanes, want.Label); l.Value != want.Value || l.Role != want.Role || l.Off != want.Off || l.Check != want.Check || l.Note != want.Note {
			t.Errorf("%s: %+v, want %+v", want.Label, l, want)
		}
	}
	if got.Update != "coswitch use checkout-staging" {
		t.Errorf("update = %q", got.Update)
	}
}

// A language version is a directory on PATH and no variable, so a terminal switched before settings were
// kept is told by the directories it was given.
func TestATerminalSwitchedBeforeSettingsWereKeptIsNotTickedForAnotherVersion(t *testing.T) {
	w := newHereWorld(t)
	for _, v := range []string{"3.11.9", "3.12.4"} {
		bin := filepath.Join(w.a.home, ".pyenv/versions", v, "bin")
		if err := os.MkdirAll(bin, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bin, "python"), []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	const python = "contexts:\n  work:\n    versions: {python: \"3.11\"}\n"
	w.reconfigure(python)
	w.switchTo(terminal.Frame{Context: "work"})
	if l := lane(t, w.a.hereTerminal().Lanes, "python"); !l.Check {
		t.Fatalf("up to date: %+v", l)
	}
	w.reconfigure(strings.Replace(python, "3.11", "3.12", 1))
	got := w.a.hereTerminal()
	if l := lane(t, got.Lanes, "python"); l.Check || !l.Off || l.Value == "3.12" || l.Note != "context now says 3.12" || got.Update != "coswitch use work" {
		t.Errorf("%+v, update %q", l, got.Update)
	}
}

// A lane taken from a context, or a value set here, is this terminal's own change: what that context
// says later is not news about it.
func TestAValueChangedHereStaysTheTerminalsOwn(t *testing.T) {
	w, _, asked := keptWorld(t)
	frame := terminal.Frame{Context: "client", Set: map[string]string{"env.SLOT": "mine"}}
	p, err := w.a.planHere(frame)
	if err != nil {
		t.Fatal(err)
	}
	w.switchTo(frame)
	w.a.recordSettings(p)
	w.reconfigure(strings.Replace(keptContext, "saturday", "sunday", 1))
	said, _ := shownBy(t, w, asked)
	// "saved: sunday" is how a change made here is told beside what the context has.
	if !strings.Contains(said, "mine") || strings.Contains(said, "context now") || strings.Contains(said, "To update") {
		t.Errorf("a value set here:\n%s", said)
	}
}

// A terminal switched by an earlier coswitch kept only the variables: a changed context still shows, and a
// variable changed by hand is still said to be that.
func TestATerminalSwitchedBeforeSettingsWereKept(t *testing.T) {
	w, _, asked := keptWorld(t)
	w.a.state.Given = nil
	w.env["SLOT"] = "by-hand"
	said, _ := shownBy(t, w, asked)
	if strings.Contains(said, "context now") || !strings.Contains(said, "SLOT was changed outside coswitch") {
		t.Errorf("changed by hand:\n%s", said)
	}
	w.env["SLOT"] = "saturday"
	w.reconfigure(strings.Replace(keptContext, "saturday", "sunday", 1))
	said, _ = shownBy(t, w, asked)
	if !strings.Contains(said, "saturday") || !strings.Contains(said, "context now says sunday") {
		t.Errorf("changed in the context:\n%s", said)
	}
}
