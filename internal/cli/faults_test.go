package cli

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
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
