package plugins

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/loosilo/contextswitch/internal/terminal"
)

// ssh offers every key its config names beside the one it is told, and one the agent holds first, so a
// push could go out as someone else. No option takes them back: the config is then read without them.
var namesKey = []string{"identityfile", "certificatefile", "pkcs11provider"}

// sshCommand is ssh with one key and no other. When ~/.ssh/config, or the machine's, names keys, ssh reads
// a copy without them, kept for this terminal; everything else there still holds.
func sshCommand(in *Input, key string) (command string, copied *File) {
	command = "ssh -i " + terminal.Quote(key) + " -o IdentitiesOnly=yes"
	c := sshConfig{home: in.World.Home}
	c.read(filepath.Join(in.World.Home, ".ssh", "config"), "Host *", 0)
	c.read("/etc/ssh/ssh_config", "Host *", 0)
	if !c.keys {
		return command, nil
	}
	path := in.TerminalFile("ssh", "conf")
	return "ssh -F " + terminal.Quote(path) + strings.TrimPrefix(command, "ssh"), &File{Path: path,
		Data: []byte("# ~/.ssh/config without the keys it names; written by coswitch.\n" + strings.Join(c.lines, "\n") + "\n"),
		From: "git.ssh_key", Describe: func([]byte) string { return "your ssh config, without its other keys" }}
}

type sshConfig struct {
	home  string
	lines []string
	keys  bool // a line that names a key was left out
}

var sshLine = regexp.MustCompile(`^\s*([A-Za-z0-9]+)(?:\s*=\s*|\s+)(.*?)\s*$`)

// read adds a file's lines, those of the files it includes in their place. within is the block it is read
// in, which ssh goes back to after it.
func (c *sshConfig) read(path, within string, depth int) {
	b, err := os.ReadFile(path)
	if err != nil || depth > 16 { // as deep as ssh goes
		return
	}
	block := within
	for _, line := range strings.Split(string(b), "\n") {
		m := sshLine.FindStringSubmatch(line)
		if m == nil {
			continue // empty, or a comment
		}
		switch word := strings.ToLower(m[1]); {
		case slices.Contains(namesKey, word):
			c.keys = true
			continue
		case word == "host" || word == "match":
			block = line
		case word == "include" && !strings.ContainsAny(m[2], "%$"):
			for _, pattern := range strings.Fields(strings.ReplaceAll(m[2], `"`, "")) {
				pattern = ExpandHome(pattern, c.home)
				if !filepath.IsAbs(pattern) {
					pattern = filepath.Join(c.home, ".ssh", pattern)
					if strings.HasPrefix(path, "/etc/") {
						pattern = filepath.Join(filepath.Dir(path), strings.TrimPrefix(pattern, filepath.Join(c.home, ".ssh")))
					}
				}
				files, _ := filepath.Glob(pattern)
				for _, f := range files {
					c.read(f, block, depth+1)
				}
			}
			continue
		}
		c.lines = append(c.lines, line)
	}
	c.lines = append(c.lines, within)
}
