package plugins

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"

	"github.com/loosilo/contextswitch/internal/safefile"
)

// The github plugin is tools/github.yaml. This is the one thing a file cannot tell of it: whether the gh on
// this machine keeps the account of a config folder apart from another's. Before 2.75, gh read a keychain
// sign-in by its host alone and got the one made or switched to last, whatever GH_CONFIG_DIR said
// (https://github.com/cli/cli/issues/12885).

const (
	ghKeychain   = "2.24.0" // before it, gh kept every token in the folder
	ghNamed      = "2.40.0" // an older sign-in has no account name, and a newer gh goes on reading it for any folder
	ghPerAccount = "2.75.0"
)

// askedVersion marks the call in which gh is asked its version.
const askedVersion = "version"

// InVersionCheck says whether a script that answers for gh started this coswitch while another one was asking
// its version: nobody typed it.
func InVersionCheck() bool {
	c := inCall()
	return c != nil && c.Asked == askedVersion
}

// ghCaution is why the gh here, of version, may act as another account than the one signed in to folder, ""
// when it will not or nobody can tell.
func ghCaution(folder, version string) string {
	if version == "" || newer(ghKeychain, version) || !newer(ghPerAccount, version) || ghKeepsItsOwn(folder) {
		return ""
	}
	if newer(ghNamed, version) {
		return "gh " + version + " can mix up accounts; get 2.75 or newer, then sign in again"
	}
	return "gh " + version + " can mix up accounts; get 2.75 or newer from cli.github.com"
}

// ghKeepsItsOwn says whether every host of a config folder has its token in the folder's hosts.yml, as with
// `gh auth login --insecure-storage` and where there is no keychain. gh reads that one first, so the folder
// is apart whatever the version. Only the name at the start of a line is looked at; no token is kept.
func ghKeepsItsOwn(folder string) bool {
	f, err := os.Open(filepath.Join(folder, "hosts.yml"))
	if err != nil {
		return false
	}
	defer f.Close()
	hosts, own := 0, 0
	indent, counted := 0, false // of the host's own lines: those of its users are further in
	for lines := bufio.NewScanner(f); lines.Scan(); {
		line := lines.Bytes()
		key := bytes.TrimLeft(line, " ")
		switch n := len(line) - len(key); {
		case len(bytes.TrimSpace(key)) == 0 || key[0] == '#':
		case n == 0:
			hosts, indent, counted = hosts+1, 0, false
		default:
			if indent == 0 {
				indent = n
			}
			if n == indent && !counted && bytes.HasPrefix(key, []byte("oauth_token:")) {
				own, counted = own+1, true
			}
		}
	}
	return hosts > 0 && own == hosts
}

// ghVersion is the version of the gh a command typed here would run, "" without one or when it will not
// say. Asking takes some 50ms, which a switch should not pay each time.
func ghVersion(stateDir string) string {
	path, err := exec.LookPath("gh")
	if err != nil {
		return ""
	}
	return keptVersion(path, filepath.Join(stateDir, "gh-version"), func() string {
		return askGhVersion(path, filepath.Join(stateDir, "gh-none"))
	})
}

var ghSaid = regexp.MustCompile(`^gh version (\d+\.\d+\.\d+)\b`)

// askGhVersion runs `gh --version` on noConfig, a folder that is not there. From 2.40 to 2.74 gh moves the
// sign-ins of its config folder on any command, this one too, and sends the folder's token to GitHub to
// learn whose it is: asking must not do that to the person's.
//
// The gh on PATH may be a script of theirs that calls coswitch, so it is run as a plugin's call is: the
// coswitch it calls does not ask again, or the two would start each other without end.
func askGhVersion(path, noConfig string) string {
	if inCall() != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Env = append(os.Environ(), "GH_CONFIG_DIR="+noConfig, "GH_NO_UPDATE_NOTIFIER=1", "GH_TELEMETRY=false")
	startCall(cmd, "github", askedVersion, nil)
	// What a script started holds the shell function's descriptors too, and the shell would wait for it.
	cmd.Cancel = func() error { stopCall(cmd); return nil }
	cmd.WaitDelay = 100 * time.Millisecond // for one that stopCall could not end
	out, err := cmd.Output()
	if m := ghSaid.FindSubmatch(out); err == nil && m != nil {
		return string(m[1])
	}
	return ""
}

// keptVersion is what ask says of the program at path, asked again only when the program changes.
func keptVersion(path, file string, ask func() string) string {
	program := programAt(path)
	if program != "" {
		if b, err := os.ReadFile(file); err == nil {
			if version, ok := bytes.CutPrefix(b, []byte(program+"\n")); ok {
				return string(version)
			}
		}
	}
	version := ask()
	if program != "" && version != "" {
		_ = safefile.Write(file, []byte(program+"\n"+version), 0o600) // not kept: it is asked again
	}
	return version
}

// programAt names the gh at path as it is now, "" when the file cannot tell which gh runs: a script, or a
// version manager's shim.
func programAt(path string) string {
	real, err := filepath.EvalSymlinks(path)
	if err != nil || filepath.Base(real) != "gh" {
		return ""
	}
	f, err := os.Open(real)
	if err != nil {
		return ""
	}
	defer f.Close()
	start := make([]byte, 2)
	info, err := f.Stat()
	if _, readErr := f.Read(start); err != nil || readErr != nil || string(start) == "#!" {
		return ""
	}
	return fmt.Sprintf("%s %d %d", real, info.Size(), info.ModTime().UnixNano())
}
