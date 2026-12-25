package plugins

import (
	"fmt"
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
func sshCommand(in *Input, key string) (command string, copies []File) {
	command = "ssh -i " + terminal.Quote(key) + " -o IdentitiesOnly=yes"
	c := sshCopy{in: in}
	mine, _ := c.without(filepath.Join(in.World.Home, ".ssh", "config"), 0)
	machine := "/etc/ssh/ssh_config"
	machines, changed := c.without(machine, 0)
	if !c.keys {
		return command, nil
	}
	if changed {
		machine = c.keep(machines)
	}
	path := in.TerminalFile("ssh", "conf")
	c.add(path, "# ~/.ssh/config without the keys it names; written by coswitch.\n"+mine+"\nMatch all\n  "+include(machine)+"\n")
	return "ssh -F " + terminal.Quote(path) + strings.TrimPrefix(command, "ssh"), c.files
}

type sshCopy struct {
	in    *Input
	files []File
	keys  bool // a line that names a key was left out
}

var sshLine = regexp.MustCompile(`^(\s*)([A-Za-z0-9]+)(?:\s*=\s*|\s+)(.*?)\s*$`)

// without is a config without the keys it names, and whether that differs from the file. A file it includes
// is included from the same place, so that it holds under the same Host or Match.
func (c *sshCopy) without(path string, depth int) (text string, changed bool) {
	b, err := os.ReadFile(path)
	if err != nil || depth > 16 { // as deep as ssh goes
		return "", false
	}
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		m := sshLine.FindStringSubmatch(line)
		if m == nil {
			out = append(out, line)
			continue
		}
		word, args := strings.ToLower(m[2]), sshArgs(m[3])
		switch {
		case slices.Contains(namesKey, word):
			c.keys, changed = true, true
		case word == "proxyjump" && len(args) > 0 && !strings.EqualFold(args[0], "none"):
			out, changed = append(out, m[1]+"ProxyCommand "+throughJump(args[0])), true
		case word == "include" && !strings.ContainsAny(m[3], "%$"):
			for _, pattern := range args {
				full := ExpandHome(pattern, c.in.World.Home)
				if !filepath.IsAbs(full) {
					dir := filepath.Join(c.in.World.Home, ".ssh")
					if strings.HasPrefix(path, "/etc/") {
						dir = "/etc/ssh"
					}
					full, changed = filepath.Join(dir, full), true
				}
				files, _ := filepath.Glob(full)
				for _, f := range files {
					if inner, differs := c.without(f, depth+1); differs {
						f, changed = c.keep(inner), true
					}
					out = append(out, m[1]+include(f))
				}
			}
		default:
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n"), changed
}

var sshArg = regexp.MustCompile(`"([^"]*)"|(\S+)`)

// sshArgs are the words of a line's value, each quoted or not, up to a comment.
func sshArgs(value string) []string {
	var out []string
	for _, m := range sshArg.FindAllStringSubmatch(value, -1) {
		if strings.HasPrefix(m[2], "#") {
			break
		}
		out = append(out, m[1]+m[2])
	}
	return out
}

func include(path string) string { return `Include "` + path + `"` }

// throughJump is what ssh does for ProxyJump, but with the person's own config: the machine on the way is
// signed in to with the key they have for it.
func throughJump(value string) string {
	hops := strings.Split(value, ",")
	last := strings.TrimSpace(hops[len(hops)-1])
	if host := last[strings.LastIndex(last, "@")+1:]; !strings.HasPrefix(last, "ssh://") && strings.Contains(host, ":") {
		last = "ssh://" + last // the only way to give ssh a host with its port
	}
	before := ""
	if len(hops) > 1 {
		before = "-J " + terminal.Quote(strings.Join(hops[:len(hops)-1], ",")) + " "
	}
	return "ssh " + before + "-W '[%h]:%p' " + terminal.Quote(last)
}

// keep writes a file that is included, and says where.
func (c *sshCopy) keep(text string) string {
	path := c.in.TerminalFile(fmt.Sprintf("ssh-%d", len(c.files)+1), "conf")
	c.add(path, text)
	return path
}

func (c *sshCopy) add(path, text string) {
	c.files = append(c.files, File{Path: path, Data: []byte(text), From: "git.ssh_key",
		Describe: func([]byte) string { return "your ssh config, without its other keys" }})
}
