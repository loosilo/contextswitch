package secret

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These unit tests exercise the subprocess boundary without accessing a user's keychain.
// The end-to-end scripts exercise the real stores.
func commandFixture(t *testing.T, name, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CAPTURE", filepath.Join(dir, "capture"))
	return filepath.Join(dir, "capture")
}

func TestSecretToolLookupFailure(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		missing    bool
	}{
		{"missing", "exit 1", true},
		{"service error", "echo 'service unavailable' >&2; exit 1", false},
		{"unexpected exit", "exit 2", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			commandFixture(t, "secret-tool", tc.body)
			_, err := (secretTool{}).Get("dev/TOKEN")
			if err == nil || errors.Is(err, ErrNotFound) != tc.missing {
				t.Fatalf("Get error = %v; missing = %v", err, tc.missing)
			}
		})
	}
}

func TestSecretToolLookupReportsServiceError(t *testing.T) {
	commandFixture(t, "secret-tool", "echo 'keyring is locked' >&2; exit 1")
	_, err := (secretTool{}).Get("dev/TOKEN")
	if err == nil || !strings.Contains(err.Error(), "keyring is locked") {
		t.Fatalf("Get error = %v; want keyring diagnostic", err)
	}
}

func TestSecretToolCommands(t *testing.T) {
	capture := commandFixture(t, "secret-tool", `printf '%s\n' "$@" > "$CAPTURE"
case "$1" in
 store) cat >> "$CAPTURE" ;;
 lookup) printf 'value with spaces\n' ;;
esac
`)
	s := secretTool{}
	value := "a secret\nwith quotes \" and spaces"
	if err := s.Set("dev/TOKEN", value); err != nil {
		t.Fatal(err)
	}
	assertCapture(t, capture, "store\n--label\ncoswitch: dev/TOKEN\nservice\ncoswitch\nitem\ndev/TOKEN\n"+value)
	got, err := s.Get("dev/TOKEN")
	if err != nil || got != "value with spaces\n" {
		t.Fatalf("Get = %q, %v", got, err)
	}
	assertCapture(t, capture, "lookup\nservice\ncoswitch\nitem\ndev/TOKEN\n")
	if err := s.Delete("dev/TOKEN"); err != nil {
		t.Fatal(err)
	}
	assertCapture(t, capture, "clear\nservice\ncoswitch\nitem\ndev/TOKEN\n")
	if s.Where() != "Secret Service" {
		t.Fatal(s.Where())
	}
}

func TestSecretToolWriteFailures(t *testing.T) {
	for _, op := range []string{"store", "clear"} {
		t.Run(op, func(t *testing.T) {
			t.Setenv("FAIL_OP", op)
			commandFixture(t, "secret-tool", `if [ "$1" = "$FAIL_OP" ]; then echo 'permission denied' >&2; exit 1; fi`)
			s := secretTool{}
			var err error
			if op == "store" {
				err = s.Set("dev/TOKEN", "value")
			} else {
				err = s.Delete("dev/TOKEN")
			}
			if err == nil || !strings.Contains(err.Error(), "permission denied") {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestSecretToolDeleteKeepsLookupError(t *testing.T) {
	capture := commandFixture(t, "secret-tool", `printf '%s\n' "$1" >> "$CAPTURE"; exit 1`)
	if err := (secretTool{}).Delete("dev/TOKEN"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	assertCapture(t, capture, "lookup\n")
}

func TestKeychainGet(t *testing.T) {
	for _, tc := range []struct{ name, output, want string }{
		{"text", "password: \"a value\"\n", "a value"},
		{"hex", "password: 0x610A62  \"a\\nb\"\n", "a\nb"},
		{"empty", "password: \"\"\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("RESPONSE", tc.output)
			capture := commandFixture(t, "security", `printf '%s\n' "$@" > "$CAPTURE"; printf '%s' "$RESPONSE" >&2`)
			k := keychain{file: "/tmp/test keychain"}
			got, err := k.Get("dev/TOKEN")
			if err != nil || got != tc.want {
				t.Fatalf("Get = %q, %v", got, err)
			}
			assertCapture(t, capture, "find-generic-password\n-s\ncoswitch\n-a\ndev/TOKEN\n-g\n/tmp/test keychain\n")
		})
	}
}

func TestKeychainSetUsesStdin(t *testing.T) {
	capture := commandFixture(t, "security", `printf '%s\n' "$@" > "$CAPTURE"; cat >> "$CAPTURE"`)
	file := filepath.Join(t.TempDir(), "test keychain")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	k := keychain{file: file}
	if err := k.Set("dev/TOKEN", "a\nb"); err != nil {
		t.Fatal(err)
	}
	assertCapture(t, capture, "-i\nadd-generic-password -U -s coswitch -a \"dev/TOKEN\" -l \"coswitch: dev/TOKEN\" -X 610a62 \""+file+"\"\n")
	if k.Where() != "keychain test keychain" || (&keychain{}).Where() != "macOS Keychain" {
		t.Fatal("wrong keychain description")
	}
}

func TestKeychainDelete(t *testing.T) {
	capture := commandFixture(t, "security", `printf '%s\n' "$@" > "$CAPTURE"`)
	if err := (&keychain{}).Delete("dev/TOKEN"); err != nil {
		t.Fatal(err)
	}
	assertCapture(t, capture, "delete-generic-password\n-s\ncoswitch\n-a\ndev/TOKEN\n")
}

func TestKeychainFailures(t *testing.T) {
	for _, op := range []string{"get", "set", "delete"} {
		for _, missing := range []bool{false, true} {
			t.Run(op+"/"+map[bool]string{true: "missing", false: "denied"}[missing], func(t *testing.T) {
				message := "permission denied"
				if missing {
					message = "The specified item could not be found in the keychain."
				}
				t.Setenv("RESPONSE", message)
				commandFixture(t, "security", `echo "$RESPONSE" >&2; exit 1`)
				k := &keychain{}
				var err error
				switch op {
				case "get":
					_, err = k.Get("dev/TOKEN")
				case "set":
					err = k.Set("dev/TOKEN", "value")
				case "delete":
					err = k.Delete("dev/TOKEN")
				}
				wantMissing := missing && op != "set"
				if err == nil || errors.Is(err, ErrNotFound) != wantMissing {
					t.Fatalf("error = %v; missing = %v", err, wantMissing)
				}
			})
		}
	}
}

// security and secret-tool begin their own messages with their name, so the error must not add it again.
func TestErrorsNameTheToolOnce(t *testing.T) {
	keychainOp := map[string]func() error{
		"get":    func() error { _, err := (&keychain{}).Get("dev/TOKEN"); return err },
		"set":    func() error { return (&keychain{}).Set("dev/TOKEN", "value") },
		"delete": func() error { return (&keychain{}).Delete("dev/TOKEN") },
	}
	secretToolOp := map[string]func() error{
		"get":    func() error { _, err := (secretTool{}).Get("dev/TOKEN"); return err },
		"set":    func() error { return (secretTool{}).Set("dev/TOKEN", "value") },
		"delete": func() error { return (secretTool{}).Delete("dev/TOKEN") },
	}
	for _, tc := range []struct {
		tool, said string
		ops        map[string]func() error
	}{
		{"security", "security: SecKeychainItemDelete: User interaction is not allowed.", keychainOp},
		{"security", "permission denied", keychainOp},
		{"secret-tool", "secret-tool: Cannot autolaunch D-Bus without X11 $DISPLAY", secretToolOp},
		{"secret-tool", "permission denied", secretToolOp},
	} {
		for op, run := range tc.ops {
			t.Run(tc.tool+"/"+op+"/"+tc.said, func(t *testing.T) {
				t.Setenv("RESPONSE", tc.said)
				commandFixture(t, tc.tool, `echo "$RESPONSE" >&2; exit 1`)
				err := run()
				if err == nil {
					t.Fatal("no error")
				}
				body := strings.TrimPrefix(tc.said, tc.tool+": ")
				if !strings.HasPrefix(err.Error(), tc.tool+": "+body) || strings.Count(err.Error(), tc.tool+":") != 1 {
					t.Fatalf("error = %q; want %s: %s once, with nothing before it", err, tc.tool, body)
				}
			})
		}
	}
}

func TestDeleteCommandRemovesTheItemOnThatSystem(t *testing.T) {
	for _, tc := range []struct {
		name  string
		store Store
		item  string
		want  string
	}{
		{"login keychain", &keychain{}, "dev/TOKEN", "security delete-generic-password -s coswitch -a 'dev/TOKEN'"},
		{"keychain file", &keychain{file: "/tmp/my keys/test.keychain-db"}, "dev/TOKEN",
			"security delete-generic-password -s coswitch -a 'dev/TOKEN' '/tmp/my keys/test.keychain-db'"},
		{"quotes in the item", &keychain{}, "it's/TOKEN", `security delete-generic-password -s coswitch -a 'it'\''s/TOKEN'`},
		{"secret service", secretTool{}, "first user/API_TOKEN", "secret-tool clear service coswitch item 'first user/API_TOKEN'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.store.DeleteCommand(tc.item); got != tc.want {
				t.Fatalf("DeleteCommand = %q; want %q", got, tc.want)
			}
		})
	}
}

func assertCapture(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("command input = %q; want %q", got, want)
	}
}

func TestStoreErrorsKeepDiagnosticWithoutExitStatus(t *testing.T) {
	for _, tool := range []string{"security", "secret-tool"} {
		t.Run(tool, func(t *testing.T) {
			commandFixture(t, tool, "echo 'permission denied' >&2; exit 1")
			var err error
			if tool == "security" {
				err = (&keychain{}).Set("violet/TOKEN", "invented")
			} else {
				err = (secretTool{}).Set("violet/TOKEN", "invented")
			}
			if err == nil || strings.Contains(err.Error(), "exit status") || !strings.Contains(err.Error(), "permission denied") {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestMissingKeychainNeverStartsInteractiveSecurity(t *testing.T) {
	capture := commandFixture(t, "security", `echo called > "$CAPTURE"`)
	k := &keychain{file: filepath.Join(t.TempDir(), "missing.keychain-db")}
	err := k.Set("violet/TOKEN", "invented")
	if err == nil || !strings.Contains(err.Error(), "create-keychain") {
		t.Fatalf("error = %v; want a repair", err)
	}
	if _, err := os.Stat(capture); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("security was started: %v", err)
	}
}
