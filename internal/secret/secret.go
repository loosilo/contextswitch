// Package secret keeps secret values in the system's store: the macOS Keychain, or the Secret
// Service (GNOME Keyring, KWallet) on Linux. Values go to the store on stdin, never on a command
// line, where other users could read them from the process list.
package secret

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/loosilo/contextswitch/internal/terminal"
)

const service = "coswitch"
const storeTimeout = 30 * time.Second

// ErrNotFound is what a store returns for an item it does not have.
var ErrNotFound = errors.New("not found")

// UnavailableError means a write was rejected before starting the system store.
type UnavailableError struct{ Path string }

func (e *UnavailableError) Error() string { return e.Message("") }

// Message shortens a path under home while keeping the repair command's target unchanged.
func (e *UnavailableError) Message(home string) string {
	path, commandPath := e.Path, terminal.Quote(e.Path)
	if home != "" && strings.HasPrefix(path, home+string(os.PathSeparator)) {
		relative := strings.TrimPrefix(path, home+string(os.PathSeparator))
		path, commandPath = "~/"+relative, "~/"+terminal.Quote(relative)
	}
	return fmt.Sprintf("keychain %s is unavailable; create it with `security create-keychain %s` or choose an existing keychain with COSWITCH_KEYCHAIN", path, commandPath)
}

type Store interface {
	Items() ([]string, error)
	Get(item string) (string, error)
	Set(item, value string) error
	Delete(item string) error
	Where() string
	// DeleteCommand is the shell command that removes item from this store.
	DeleteCommand(item string) string
}

// Open returns the store of this system. COSWITCH_KEYCHAIN names a keychain file to use instead
// of the login keychain (tests and demos use a throwaway one).
func Open() (Store, error) {
	switch runtime.GOOS {
	case "darwin":
		k := &keychain{file: os.Getenv("COSWITCH_KEYCHAIN")}
		if _, err := k.availableFile(); err != nil {
			return nil, err
		}
		return k, nil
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
	cmd, cancel := storeCommand("security", k.with("find-generic-password", "-s", service, "-a", item, "-g")...)
	defer cancel()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if strings.Contains(stderr.String(), "could not be found") {
			return "", ErrNotFound
		}
		return "", toolError("security", diagnostic(stderr.Bytes(), err))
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
	file, err := k.availableFile()
	if err != nil {
		return err
	}
	// `security -i` reads the command from stdin, so the value never appears in argv.
	line := fmt.Sprintf("add-generic-password -U -s %s -a %q -l %q -X %s", service, item, "coswitch: "+item, hex.EncodeToString([]byte(value)))
	line += fmt.Sprintf(" %q", file)
	out, err := runTool("security", strings.NewReader(line+"\n"), "-i")
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(out)) > 0 {
		return toolError("security", string(out))
	}
	return nil
}

func (k *keychain) Delete(item string) error {
	cmd, cancel := storeCommand("security", k.with("delete-generic-password", "-s", service, "-a", item)...)
	defer cancel()
	out, err := cmd.CombinedOutput()
	if err != nil {
		if strings.Contains(string(out), "could not be found") {
			return ErrNotFound
		}
		return toolError("security", diagnostic(out, err))
	}
	return nil
}

// secretTool uses libsecret's secret-tool, which reads values from stdin.
type secretTool struct{}

func (secretTool) Where() string { return "Secret Service" }

func (secretTool) Get(item string) (string, error) {
	cmd, cancel := storeCommand("secret-tool", "lookup", "service", service, "item", item)
	defer cancel()
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			if exit.ExitCode() == 1 && len(exit.Stderr) == 0 {
				return "", ErrNotFound
			}
			return "", toolError("secret-tool", diagnostic(exit.Stderr, err))
		}
		return "", toolError("secret-tool", err.Error())
	}
	return string(out), nil
}

func (secretTool) Set(item, value string) error {
	cmd, cancel := storeCommand("secret-tool", "store", "--label", "coswitch: "+item, "service", service, "item", item)
	defer cancel()
	cmd.Stdin = strings.NewReader(value)
	if out, err := cmd.CombinedOutput(); err != nil {
		return toolError("secret-tool", diagnostic(out, err))
	}
	return nil
}

func (s secretTool) Delete(item string) error {
	if _, err := s.Get(item); err != nil {
		return err
	}
	cmd, cancel := storeCommand("secret-tool", "clear", "service", service, "item", item)
	defer cancel()
	if out, err := cmd.CombinedOutput(); err != nil {
		return toolError("secret-tool", diagnostic(out, err))
	}
	return nil
}

func (k *keychain) DeleteCommand(item string) string {
	cmd := "security delete-generic-password -s " + service + " -a " + terminal.Quote(item)
	if k.file != "" {
		cmd += " " + terminal.Quote(k.file)
	}
	return cmd
}

func (secretTool) DeleteCommand(item string) string {
	return "secret-tool clear service " + service + " item " + terminal.Quote(item)
}

// toolError is what a store's tool said, led by the tool's name unless the tool said it already:
// security and secret-tool both begin their messages with it.
func toolError(tool, said string) error {
	said = strings.TrimSpace(said)
	if strings.HasPrefix(said, tool+":") {
		return errors.New(said)
	}
	return fmt.Errorf("%s: %s", tool, said)
}

// runTool bounds dialogs and an unavailable Secret Service. Values never enter argv.
func runTool(name string, input *strings.Reader, args ...string) ([]byte, error) {
	cmd, cancel := storeCommand(name, args...)
	defer cancel()
	if input != nil {
		cmd.Stdin = input
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, toolError(name, diagnostic(out, err))
	}
	return out, nil
}

func diagnostic(out []byte, err error) string {
	if len(bytes.TrimSpace(out)) > 0 {
		return string(out)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if exit.ExitCode() == -1 {
			return fmt.Sprintf("secret store did not finish within %s; unlock it and try again", storeTimeout)
		}
		return "secret store refused the operation; check that it is running and unlocked"
	}
	return err.Error()
}

func storeCommand(name string, args ...string) (*exec.Cmd, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	return cmd, cancel
}

func (k *keychain) availableFile() (string, error) {
	file := k.file
	if file == "" {
		out, err := runTool("security", nil, "default-keychain", "-d", "user")
		if err != nil {
			return "", fmt.Errorf("%w; create or select a default keychain in Keychain Access, or set COSWITCH_KEYCHAIN to an existing keychain file", err)
		}
		file = strings.Trim(strings.TrimSpace(string(out)), `"`)
	}
	if file == "" {
		return "", errors.New("no default keychain; select one in Keychain Access or set COSWITCH_KEYCHAIN to an existing file")
	}
	if info, err := os.Stat(file); err != nil || info.IsDir() {
		return "", &UnavailableError{Path: file}
	}
	return file, nil
}
