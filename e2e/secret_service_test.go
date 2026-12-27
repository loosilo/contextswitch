package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSecretServiceRequiresPassingScript(t *testing.T) {
	const passed = "--- PASS: TestScripts/secrets (0.1s)\n--- PASS: TestScripts/secret-fix (0.1s)\n--- PASS: TestScripts/first-hints (0.1s)\n--- PASS: TestScripts/secret-prune (0.1s)\n--- PASS: TestScripts/secret-removal (0.1s)\n--- PASS: TestScripts/import-env (0.1s)\n--- PASS: TestScripts/keychain-template (0.1s)\n--- PASS: TestScripts/latest-word (0.1s)\n--- PASS: TestScripts/import-reference (0.1s)\n--- PASS: TestScripts/form-address (0.1s)\n--- PASS: TestScripts/new-keychain (0.1s)\n--- PASS: TestScripts/new-cancel (0.1s)\n"
	for _, tc := range []struct {
		name, output, status string
		wantOK               bool
	}{
		{"no matching tests", "testing: warning: no tests to run", "0", false},
		{"passed", passed, "0", true},
		{"only original scenario", "--- PASS: TestScripts/secrets (0.1s)", "0", false},
		{"missing secrets", strings.ReplaceAll(passed, "--- PASS: TestScripts/secrets (0.1s)\n", ""), "0", false},
		{"missing secret fix", strings.ReplaceAll(passed, "--- PASS: TestScripts/secret-fix (0.1s)\n", ""), "0", false},
		{"missing first hints", strings.ReplaceAll(passed, "--- PASS: TestScripts/first-hints (0.1s)\n", ""), "0", false},
		{"missing removal", strings.ReplaceAll(passed, "--- PASS: TestScripts/secret-removal (0.1s)\n", ""), "0", false},
		{"missing prune", strings.ReplaceAll(passed, "--- PASS: TestScripts/secret-prune (0.1s)\n", ""), "0", false},
		{"missing import", strings.ReplaceAll(passed, "--- PASS: TestScripts/import-env (0.1s)\n", ""), "0", false},
		{"missing keychain template", strings.ReplaceAll(passed, "--- PASS: TestScripts/keychain-template (0.1s)\n", ""), "0", false},
		{"missing latest word", strings.ReplaceAll(passed, "--- PASS: TestScripts/latest-word (0.1s)\n", ""), "0", false},
		{"missing import reference", strings.ReplaceAll(passed, "--- PASS: TestScripts/import-reference (0.1s)\n", ""), "0", false},
		{"missing form address", strings.ReplaceAll(passed, "--- PASS: TestScripts/form-address (0.1s)\n--- PASS: TestScripts/new-keychain (0.1s)\n--- PASS: TestScripts/new-cancel (0.1s)\n", ""), "0", false},
		{"missing new keychain", strings.ReplaceAll(passed, "--- PASS: TestScripts/new-keychain (0.1s)\n", ""), "0", false},
		{"missing new cancellation", strings.ReplaceAll(passed, "--- PASS: TestScripts/new-cancel (0.1s)\n", ""), "0", false},
		{"failed after pass", passed, "1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			// Only the driver's handling of go test output is under test; no keyring is opened.
			for name, body := range map[string]string{
				"gnome-keyring-daemon": "cat >/dev/null",
				"gdbus":                "printf '(uint32 1,)\\n'",
				"ps":                   "echo gnome-keyring-daemon",
				"go":                   "printf '%s\\n' \"$TEST_GO_OUTPUT\"; exit \"$TEST_GO_STATUS\"",
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("TEST_GO_OUTPUT", tc.output)
			t.Setenv("TEST_GO_STATUS", tc.status)
			out, code, err := bounded(exec.Command("bash", "secret-service.sh"), 5*time.Second)
			if err != nil {
				t.Fatalf("driver: %v\n%s", err, out)
			}
			if (code == 0) != tc.wantOK {
				t.Fatalf("exit = %d; want success %v\n%s", code, tc.wantOK, out)
			}
		})
	}
}
