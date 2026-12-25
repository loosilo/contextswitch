package cli

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/aws"
)

func TestHistoryRefusesANegativeNumber(t *testing.T) {
	a, _, _ := commandApp(t)
	a.world.StateDir = t.TempDir()
	if err := os.WriteFile(a.historyPath(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := a.historyCmd()
	cmd.SetArgs([]string{"--number=-1"})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "run `coswitch history --number 20`") {
		t.Fatalf("history --number=-1: %v", err)
	}
}

// `aws sso login` can exit 0 and cache nothing, when it writes where coswitch does not read.
func TestDiscoverSaysWhenSigningInLeftNoToken(t *testing.T) {
	for name, cached := range map[string]string{"no file": "", "no access token": `{"expiresAt":"2030-01-01T00:00:00Z"}`} {
		t.Run(name, func(t *testing.T) {
			w := newHereWorld(t)
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "aws"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)
			sum := sha1.Sum([]byte("harbor"))
			token := filepath.Join(w.a.home, ".aws", "sso", "cache", hex.EncodeToString(sum[:])+".json")
			if err := os.Remove(token); err != nil {
				t.Fatal(err)
			}
			if cached != "" {
				if err := os.WriteFile(token, []byte(cached), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := aws.Load(w.a.home)
			if err != nil {
				t.Fatal(err)
			}
			err = w.a.readSessions(&discovery{aws: cfg, sessions: []string{"harbor"}})
			var status exitError
			if !errors.As(err, &status) || status != 4 {
				t.Fatalf("err = %v", err)
			}
			said := w.a.stderr.(*bytes.Buffer).String()
			if !strings.Contains(said, "left no token") || !strings.Contains(said, "`aws sso login --sso-session harbor`") {
				t.Errorf("said:\n%s", said)
			}
		})
	}
}

// kubectl rejects a current-context that names no context, or one whose cluster or user is gone.
func TestHereShowsNoClusterThatKubectlWouldReject(t *testing.T) {
	for name, current := range map[string]string{
		"no such context": "current-context: gone\n",
		"no such cluster": "current-context: orphan\ncontexts:\n- {name: orphan, context: {cluster: deleted, user: u}}\nusers:\n- {name: u, user: {}}\n",
		"no such user":    "current-context: orphan\ncontexts:\n- {name: orphan, context: {cluster: c, user: deleted}}\nclusters:\n- {name: c, cluster: {server: 'https://localhost:1'}}\n",
	} {
		t.Run(name, func(t *testing.T) {
			w := newHereWorld(t)
			path := filepath.Join(w.a.home, ".kube", "config")
			if err := os.WriteFile(path, []byte("apiVersion: v1\nkind: Config\n"+current), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, l := range w.a.hereTerminal().Lanes {
				if l.Label == "kubectl" && (l.Value != "" || l.Note != "") {
					t.Errorf("kubectl = %+v", l)
				}
			}
		})
	}
}

func TestTakeCompletesLanesThenTheContextsThatHaveThem(t *testing.T) {
	complete := func(args ...string) []string {
		w := newHereWorld(t)
		out := w.a.stderr.(*bytes.Buffer)
		root := w.a.commands()
		root.SetArgs(append([]string{"__complete", "take"}, args...))
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, line := range strings.Split(out.String(), "\n") {
			if line != "" && !strings.HasPrefix(line, ":") && !strings.HasPrefix(line, "Completion ended") {
				name, _, _ := strings.Cut(line, "\t")
				names = append(names, name)
			}
		}
		return names
	}
	for _, c := range []struct {
		args []string
		want []string
	}{
		{[]string{""}, []string{"variables", "aws", "kubectl"}},
		{[]string{"aws", ""}, []string{"checkout-staging", "checkout-prod"}},
		{[]string{"kubectl", ""}, []string{"checkout-staging", "checkout-prod", "ledger"}},
		{[]string{"aws", "ledger", ""}, nil},
	} {
		if got := complete(c.args...); !slices.Equal(got, c.want) {
			t.Errorf("take %q offers %q, want %q", c.args, got, c.want)
		}
	}
}
