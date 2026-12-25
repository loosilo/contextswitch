package plugins

import (
	"cmp"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// ssh offers every key its config names beside the one it is told, and one the agent holds first, so a
// push could go out as someone else. No option takes them back: the config is then read without them.
var namesKey = []string{"identityfile", "certificatefile", "pkcs11provider"}

// sshCommand is ssh with one key and no other. When ~/.ssh/config, or the machine's, names keys, ssh reads
// a copy without them, kept for this terminal; everything else there still holds. notes say which lines
// could not be followed. A config that includes deeper than ssh goes gets no copy: ssh reads it, and
// refuses it.
func sshCommand(in *Input, key string) (command string, copies []File, notes []string) {
	command = "ssh -i " + terminal.Quote(key) + " -o IdentitiesOnly=yes"
	c := sshCopy{in: in}
	mine, _ := c.without(filepath.Join(in.World.Home, ".ssh", "config"), 0)
	machine := "/etc/ssh/ssh_config"
	machines, changed := c.without(machine, 0)
	if c.refused != "" {
		return command, nil, []string{"ssh refuses " + c.refused + ": too many recursive includes"}
	}
	if !c.keys {
		return command, nil, c.notes
	}
	if changed {
		machine = c.keep(machines)
	}
	path := in.TerminalFile("ssh", "conf")
	c.add(path, "# ~/.ssh/config without the keys it names; written by coswitch.\n"+mine+"\nMatch all\n  "+include(machine)+"\n")
	return "ssh -F " + terminal.Quote(path) + strings.TrimPrefix(command, "ssh"), c.files, c.notes
}

type sshCopy struct {
	in    *Input
	files []File
	keys  bool // a line that names a key was left out
	notes []string
	// refused is the config ssh would not read, for including too deep; nothing more is read then.
	refused string
}

var sshLine = regexp.MustCompile(`^(\s*)"?([A-Za-z0-9]+)"?(?:\s*=\s*|\s+)(.*?)\s*$`)

// without is a config without the keys it names, and whether that differs from the file. A file it includes
// is included from the same place, so that it holds under the same Host or Match.
func (c *sshCopy) without(path string, depth int) (text string, changed bool) {
	if depth > 16 { // as deep as ssh goes
		c.refused = "~/.ssh/config"
		if strings.HasPrefix(path, "/etc/") {
			c.refused = "/etc/ssh/ssh_config"
		}
	}
	// One file too deep and ssh gives up on all of it. Reading on would take 3^17 ways through a config
	// that includes itself three times.
	if c.refused != "" {
		return "", false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var out []string
	for n, line := range strings.Split(string(b), "\n") {
		m := sshLine.FindStringSubmatch(line)
		if m == nil {
			out = append(out, line)
			continue
		}
		word := strings.ToLower(m[2])
		args, ok := sshArgs(m[3])
		switch {
		case slices.Contains(namesKey, word):
			c.keys, changed = true, true
		case word == "proxyjump" && len(args) > 0 && !strings.EqualFold(args[0], "none"):
			out, changed = append(out, m[1]+"ProxyCommand "+throughJump(args[0])), true
		case word == "include":
			if !ok || len(args) == 0 || slices.Contains(args, "") {
				// ssh refuses the whole config for such a line, and says so of the copy too.
				c.tell(path, n, "ssh cannot read it either")
				out = append(out, line)
				continue
			}
			for _, arg := range args {
				pattern, followed := c.pattern(path, arg)
				var files []string
				var err error
				if followed {
					files, err = glob(pattern)
				}
				if !followed || err != nil || slices.ContainsFunc(files, sshExpands) {
					// ssh reads it itself, keys and all.
					c.tell(path, n, "its keys are still offered")
					if strings.HasPrefix(path, "/etc/") && !strings.ContainsAny(arg[:1], "/~$%") {
						arg, changed = "/etc/ssh/"+arg, true
					}
					out = append(out, m[1]+"Include "+sshQuote(arg))
					continue
				}
				changed = changed || !filepath.IsAbs(ExpandHome(arg, c.in.World.Home))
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

// sshArgs are the words of a line's value, as ssh splits them: a quote of either kind may open and close
// anywhere in a word, a backslash escapes a quote, a backslash or an unquoted space, and # starts a
// comment only where a word would start. Not ok is a quote left open.
func sshArgs(value string) (args []string, ok bool) {
	var word strings.Builder
	var quote byte
	in := false
	for i := 0; i < len(value); i++ {
		c := value[i]
		space := c == ' ' || c == '\t'
		if !in && space {
			continue
		}
		if !in && c == '#' {
			break
		}
		in = true
		switch {
		case c == '\\' && i+1 < len(value) && (strings.IndexByte(`'"\`, value[i+1]) >= 0 || quote == 0 && value[i+1] == ' '):
			i++
			word.WriteByte(value[i])
		case quote == 0 && space:
			args, in = append(args, word.String()), false
			word.Reset()
		case quote == 0 && (c == '"' || c == '\''):
			quote = c
		case c == quote:
			quote = 0
		default:
			word.WriteByte(c)
		}
	}
	if in {
		args = append(args, word.String())
	}
	return args, quote == 0
}

// pattern is what an Include's word matches, for glob. It is not followed when only ssh can
// say: a ${VARIABLE} or a %token, a home nobody here knows, brackets that are more than a plain set, or a
// wildcard such as .* that takes . and .. as well.
func (c *sshCopy) pattern(from, arg string) (pattern string, followed bool) {
	if sshExpands(arg) || !plainSets(arg) || takesDots(plainSlashes(arg)) {
		return "", false
	}
	dir, rest := filepath.Join(c.in.World.Home, ".ssh"), arg
	if strings.HasPrefix(from, "/etc/") {
		dir = "/etc/ssh"
	}
	if name, after, _ := strings.Cut(arg, "/"); strings.HasPrefix(name, "~") {
		dir, rest = c.in.World.Home, after
		if name != "~" {
			u, err := user.Lookup(name[1:])
			if err != nil {
				return "", false
			}
			dir = u.HomeDir
		}
	} else if filepath.IsAbs(arg) {
		return plainSlashes(globPattern(arg)), true
	}
	return plainSlashes(globEscape(dir) + "/" + globPattern(rest)), true
}

// sshExpands says whether an Include would not read path as it is written: a newer ssh than some takes
// ${ and % in one for a variable and a token.
func sshExpands(path string) bool { return strings.Contains(path, "${") || strings.Contains(path, "%") }

// glob is what ssh's glob(3) makes of a pattern of plain sets. filepath.Glob is not it: that tidies ./ and
// ../ out of a path, which through a link is another file, and it matches a name's leading dot.
func glob(pattern string) ([]string, error) {
	paths := []string{""}
	for i, part := range strings.Split(pattern, "/") {
		if i > 0 {
			for j := range paths {
				paths[j] += "/"
			}
		}
		if !wildcard(part) {
			for j := range paths {
				paths[j] += unescape(part)
			}
			continue
		}
		dotted := strings.HasPrefix(unescape(part), ".")
		var next []string
		for _, dir := range paths {
			entries, _ := os.ReadDir(cmp.Or(dir, ".")) // what cannot be listed matches nothing
			for _, e := range entries {
				match, err := filepath.Match(part, e.Name())
				if err != nil {
					return nil, err
				}
				if match && (dotted || !strings.HasPrefix(e.Name(), ".")) {
					next = append(next, dir+e.Name())
				}
			}
		}
		paths = next
	}
	paths = slices.DeleteFunc(paths, func(p string) bool {
		_, err := os.Lstat(p)
		return err != nil
	})
	slices.Sort(paths) // as whole paths: a-b/x before a/x
	return paths, nil
}

// wildcard says whether a part of a pattern has a *, ? or [ that is not escaped.
func wildcard(part string) bool {
	for i := 0; i < len(part); i++ {
		switch part[i] {
		case '\\':
			i++
		case '*', '?', '[':
			return true
		}
	}
	return false
}

// plainSlashes is a pattern with \/ as /, which to glob(3) parts a path like any other.
var plainSlashes = strings.NewReplacer(`\\`, `\\`, `\/`, `/`).Replace

// unescape is a part of a pattern without the backslashes that make what follows stand for itself.
func unescape(part string) string {
	var out strings.Builder
	for i := 0; i < len(part); i++ {
		if part[i] == '\\' && i+1 < len(part) {
			i++
		}
		out.WriteByte(part[i])
	}
	return out.String()
}

// takesDots says whether a wildcard of a pattern matches . or .. too, which no listing of a folder holds.
func takesDots(pattern string) bool {
	return slices.ContainsFunc(strings.Split(pattern, "/"), func(part string) bool {
		one, _ := filepath.Match(part, ".")
		two, _ := filepath.Match(part, "..")
		return wildcard(part) && strings.HasPrefix(unescape(part), ".") && (one || two)
	})
}

// plainSet is a [set] that means the same to filepath.Match as to the glob(3) of any ssh: letters, digits,
// _ and ., ranges of them, and ! to negate. ^, a ] or - on its own and [[:classes:]] do not.
var plainSet = regexp.MustCompile(`^\[!?([A-Za-z0-9_.](-[A-Za-z0-9_.])?)+\]`)

// plainSets says whether every [ of a pattern that is not escaped opens a plain set.
func plainSets(p string) bool {
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case '\\':
			i++
		case '[':
			if !plainSet.MatchString(p[i:]) {
				return false
			}
		}
	}
	return true
}

// globPattern is a glob(3) pattern of plain sets as filepath.Match takes it: it negates with ^.
func globPattern(p string) string {
	var out strings.Builder
	for i := 0; i < len(p); i++ {
		out.WriteByte(p[i])
		switch {
		case p[i] == '\\' && i+1 < len(p):
			i++
			out.WriteByte(p[i])
		case p[i] == '[' && i+1 < len(p) && p[i+1] == '!':
			i++
			out.WriteByte('^')
		}
	}
	return out.String()
}

var globEscape = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace

// sshQuote is one word of an ssh config's line.
func sshQuote(word string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(word) + `"`
}

// include is the line that reads one file and no other: ssh takes what it is given as a pattern.
func include(path string) string { return "Include " + sshQuote(globEscape(path)) }

// noteWidth is what is left of an 80 column line after "  note: ".
const noteWidth = 72

// tell notes a line of a config, once however often the config is included. The note stays on one line:
// with a long path the reason goes first, then the start of the path.
func (c *sshCopy) tell(path string, line int, why string) {
	if rest, ok := strings.CutPrefix(path, c.in.World.Home+"/"); ok {
		path = "~/" + rest
	}
	which := fmt.Sprintf(" line %d", line+1)
	note := "cannot follow " + path + which + ": " + why
	if ansi.StringWidth(note) > noteWidth {
		room := noteWidth - ansi.StringWidth("cannot follow "+which)
		if over := ansi.StringWidth(path) - room; over > 0 {
			path = ansi.TruncateLeft(path, over+1, "…")
		}
		note = "cannot follow " + path + which
	}
	if !slices.Contains(c.notes, note) {
		c.notes = append(c.notes, note)
	}
}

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
