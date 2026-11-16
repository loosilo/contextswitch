// Package secret keeps secret values in the system's store: the macOS Keychain, or the Secret
// Service (GNOME Keyring, KWallet) on Linux. Values go to the store on stdin, never on a command
// line, where other users could read them from the process list.
package secret

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/loosilo/contextswitch/internal/plugins"
)

const service = "coswitch"

type Store interface {
	Get(item string) (string, error)
	Set(item, value string) error
	Delete(item string) error
	Where() string
}

// Open returns the store of this system. COSWITCH_KEYCHAIN names a keychain file to use instead
// of the login keychain (tests and demos use a throwaway one).
func Open() (Store, error) {
	switch runtime.GOOS {
	case "darwin":
		return &keychain{file: os.Getenv("COSWITCH_KEYCHAIN")}, nil
	case "linux":
		if _, err := exec.LookPath("secret-tool"); err != nil {
			return nil, errors.New("secrets need secret-tool and a running Secret Service (GNOME Keyring or KWallet); install libsecret-tools")
		}
		return secretTool{}, nil
	}
	return nil, fmt.Errorf("secrets are not supported on %s", runtime.GOOS)
}

type keychain struct{ file string }

func (k *keychain) Where() string {
	if k.file != "" {
		return "keychain " + filepath.Base(k.file)
	}
	return "macOS Keychain"
}

func (k *keychain) with(args ...string) []string {
	if k.file != "" {
		args = append(args, k.file)
	}
	return args
}

func (k *keychain) Get(item string) (string, error) {
	cmd := exec.Command("security", k.with("find-generic-password", "-s", service, "-a", item, "-g")...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if strings.Contains(stderr.String(), "could not be found") {
			return "", plugins.ErrNoSecret
		}
		return "", fmt.Errorf("keychain: %s", strings.TrimSpace(stderr.String()))
	}
	// security prints the value on stderr: `password: "text"`, or hex when it is not printable.
	for _, line := range strings.Split(stderr.String(), "\n") {
		rest, ok := strings.CutPrefix(line, "password: ")
		if !ok {
			continue
		}
		if strings.HasPrefix(rest, "0x") {
			h, _, _ := strings.Cut(rest[2:], " ")
			b, err := hex.DecodeString(h)
			return string(b), err
		}
		return strings.TrimSuffix(strings.TrimPrefix(rest, `"`), `"`), nil
	}
	return "", nil
}

func (k *keychain) Set(item, value string) error {
	// `security -i` reads the command from stdin, so the value never appears in argv.
	line := fmt.Sprintf("add-generic-password -U -s %s -a %q -l %q -X %s", service, item, "coswitch: "+item, hex.EncodeToString([]byte(value)))
	if k.file != "" {
		line += fmt.Sprintf(" %q", k.file)
	}
	cmd := exec.Command("security", "-i")
	cmd.Stdin = strings.NewReader(line + "\n")
	out, err := cmd.CombinedOutput()
	if err != nil || len(bytes.TrimSpace(out)) > 0 {
		return fmt.Errorf("keychain: %s", strings.TrimSpace(fmt.Sprint(string(out), " ", err)))
	}
	return nil
}

func (k *keychain) Delete(item string) error {
	out, err := exec.Command("security", k.with("delete-generic-password", "-s", service, "-a", item)...).CombinedOutput()
	if err != nil {
		if strings.Contains(string(out), "could not be found") {
			return plugins.ErrNoSecret
		}
		return fmt.Errorf("keychain: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// secretTool uses libsecret's secret-tool, which reads values from stdin.
type secretTool struct{}

func (secretTool) Where() string { return "Secret Service" }

func (secretTool) Get(item string) (string, error) {
	out, err := exec.Command("secret-tool", "lookup", "service", service, "item", item).Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) == 0 {
			return "", plugins.ErrNoSecret
		}
		return "", fmt.Errorf("secret-tool: %v", err)
	}
	return string(out), nil
}

func (secretTool) Set(item, value string) error {
	cmd := exec.Command("secret-tool", "store", "--label", "coswitch: "+item, "service", service, "item", item)
	cmd.Stdin = strings.NewReader(value)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("secret-tool: %s", strings.TrimSpace(string(out)+" "+err.Error()))
	}
	return nil
}

func (s secretTool) Delete(item string) error {
	if _, err := s.Get(item); err != nil {
		return err
	}
	if out, err := exec.Command("secret-tool", "clear", "service", service, "item", item).CombinedOutput(); err != nil {
		return fmt.Errorf("secret-tool: %s", strings.TrimSpace(string(out)+" "+err.Error()))
	}
	return nil
}

// LooksSecret says whether a variable's name suggests its value should not be in plain text.
func LooksSecret(name string) bool {
	n := strings.ToUpper(name)
	for _, w := range []string{"SECRET", "PASSWORD", "PASSWD", "TOKEN", "API_KEY", "APIKEY", "PRIVATE_KEY", "ACCESS_KEY", "CREDENTIAL"} {
		if strings.Contains(n, w) {
			return true
		}
	}
	return false
}
