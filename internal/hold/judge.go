// Package hold is what `coswitch hold` knows: which parts of a line are worth stopping for, what the
// commits of a folder say about whose it is, and the message shown in the line's place. The shells have one
// list of their own, of git's words that commit nothing, and a test holds it to this package's.
package hold

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// Command is one command of a line that may use the settings of the work it is run for.
type Command struct {
	Words  []string // without what stands in front of it
	Env    []string // NAME=value set in front of it
	Dirs   []string // the folders the line goes into before it runs, as written, in turn
	Commit bool     // it makes a commit or a tag that carries an address
}

// Judge says which commands of a line are not harmless.
type Judge struct {
	Aliases map[string]string // zsh's, which it has not opened yet
	// GitAlias is what git's config has for a word git does not know itself, "" for none.
	GitAlias func(dirs []string, name string) string
}

func set(words string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(words) {
		out[w] = true
	}
	return out
}

// harmless only look at files, edit them, or concern the computer and not the work.
var harmless = set(`
 cd pushd popd dirs pwd z zi j autojump ls ll la l eza exa lsd tree find fd stat file du df
 cat bat less more head tail tac nl grep egrep fgrep rg ag wc sort uniq cut tr paste join column comm rev fold fmt split
 diff cmp sdiff delta sed awk gawk jq yq xxd od hexdump strings md5 md5sum shasum sha256sum cksum base64
 echo printf print seq yes true false : test [ [[ expr bc cal date sleep basename dirname realpath readlink mktemp
 mkdir rmdir touch cp mv rm ln chmod chown tee tar zip unzip gzip gunzip pbcopy pbpaste
 env printenv export unset set setopt unsetopt typeset declare local read alias unalias hash rehash bindkey ulimit umask
 type which whence where whatis man tldr help info history fc clear reset tput stty exit logout return trap shopt bind
 ps top htop pgrep kill pkill killall jobs fg bg wait disown lsof uptime uname hostname whoami who w id groups sw_vers
 open xdg-open code cursor subl vi vim nvim nano emacs micro hx tmux screen brew direnv coswitch`)

// front stands before a command and what follows is what counts, with the options of each that take a
// value of their own.
var front = map[string]map[string]bool{
	"sudo": set("-u -g -h -p -r -t -C -D -T -U"), "env": set("-u -S -C -P"), "nice": set("-n"),
	"xargs": set("-n -I -P -L -d -E -s -a -R -S -J"), "time": set("-o -f"), "exec": set("-a"),
	"command": nil, "builtin": nil, "noglob": nil, "nocorrect": nil, "nohup": nil,
	"if": nil, "then": nil, "elif": nil, "else": nil, "while": nil, "until": nil, "do": nil, "!": nil, "{": nil, "coproc": nil,
}

var (
	closes   = set("done fi esac } for select")
	asksOnly = set("--version --help -V -h -v version help")
	switches = set("use off back lane take set reset save") // after these the line is on other settings
	commits  = set("commit merge rebase cherry-pick revert am pull tag")
	// gitOwn are words git knows itself, which no alias can take: nobody has to be asked about them.
	gitOwn = set(`add apply archive bisect blame branch bundle checkout clean clone commit config describe diff
 fetch format-patch gc grep init log ls-files ls-remote ls-tree merge merge-base mv notes pull push range-diff
 rebase reflog remote reset restore rev-list rev-parse revert rm shortlog show show-ref sparse-checkout stash
 status submodule switch tag worktree am cherry-pick cherry clean fsck maintenance name-rev prune var help version lfs`)
	assignment  = regexp.MustCompile(`^[A-Za-z_]\w*(\[[^]]*\])?\+?=`)
	tagsMessage = regexp.MustCompile(`^(-[asmuF]|-[a-z]*[am]$|--(annotate|sign|message|file|local-user)\b)`)
	rebases     = regexp.MustCompile(`^(-r|--rebase\b)`)
	// stopsShort are the options with which git makes no commit: it refuses to, or leaves that to a later line.
	stopsShort = map[string]map[string]bool{
		"commit": set("--short --porcelain --long"), "merge": set("--ff-only --squash --no-commit"),
		"pull":        set("--ff-only"),
		"cherry-pick": set("-n --no-commit"), "revert": set("-n --no-commit"),
	}
)

// Line is the commands of line that are not harmless.
func (j *Judge) Line(line string) []Command {
	out, _ := j.line(line, nil, map[string]bool{})
	return out
}

// line judges line, run after going into dirs. switched says that it switches this terminal, and what
// comes after that cannot be judged by what the terminal has now.
func (j *Judge) line(line string, dirs []string, seen map[string]bool) (out []Command, switched bool) {
	toks, subs := scan(line)
	for _, sub := range subs {
		found, _ := j.line(sub, dirs, seen)
		out = append(out, found...)
	}
	var outer [][]string // the folders to come back to at each ")"
	for _, words := range commands(toks) {
		switch {
		case len(words) == 1 && words[0] == open:
			outer = append(outer, dirs)
		case len(words) == 1 && words[0] == closed:
			if n := len(outer) - 1; n >= 0 {
				dirs, outer = outer[n], outer[:n]
			}
		default:
			var found []Command
			found, dirs, switched = j.command(words, dirs, seen)
			out = append(out, found...)
			if switched {
				return out, true
			}
		}
	}
	return out, false
}

// command judges one command, and says where the line is after it.
func (j *Judge) command(words, dirs []string, seen map[string]bool) ([]Command, []string, bool) {
	var env []string
	for len(words) > 0 {
		w := words[0]
		if assignment.MatchString(w) {
			env, words = append(env, w), words[1:]
			continue
		}
		if value, ok := j.Aliases[w]; ok && !seen["alias "+w] {
			seen["alias "+w] = true
			found, switched := j.line(strings.TrimSpace(value+" "+quoteAll(words[1:])), dirs, seen)
			delete(seen, "alias "+w)
			for i := range found {
				found[i].Env = append(slices.Clone(env), found[i].Env...)
			}
			return found, dirs, switched
		}
		valued, ok := front[w]
		if !ok {
			break
		}
		words = words[1:]
		if w == "command" && len(words) > 0 && (words[0] == "-v" || words[0] == "-V") {
			return nil, dirs, false
		}
		for len(words) > 0 && len(words[0]) > 1 && words[0][0] == '-' {
			n := 1
			if valued[words[0]] && len(words) > 1 {
				n = 2
			}
			words = words[n:]
		}
	}
	if len(words) == 0 || closes[words[0]] {
		return nil, dirs, false
	}
	name := words[0]
	// A folder typed alone, as zsh's autocd and the alias "..." have it: it moves and runs nothing.
	if len(words) == 1 && (strings.HasSuffix(name, "/") || strings.Trim(name, ".") == "") {
		return nil, append(slices.Clone(dirs), name), false
	}
	if strings.HasPrefix(name, "/bin/") || strings.HasPrefix(name, "/usr/bin/") {
		name = path.Base(name)
	}
	here := []Command{{Words: words, Env: env, Dirs: dirs}}
	switch name {
	case "cd", "pushd":
		if to, ok := into(name, words[1:]); ok {
			dirs = append(slices.Clone(dirs), to)
		}
		return nil, dirs, false
	case "find", "fd": // it can run something on what it finds
		for i, w := range words {
			if w == "-exec" || w == "-execdir" || w == "-ok" || name == "fd" && (w == "-x" || w == "-X") {
				run := slices.DeleteFunc(slices.Clone(words[i+1:]), func(s string) bool { return s == "{}" || s == ";" || s == "+" })
				found, _, switched := j.command(run, dirs, seen)
				return found, dirs, switched
			}
		}
		return nil, dirs, false
	case ".", "source": // a startup file or a venv, not a script that does the work
		if len(words) > 1 {
			if base := path.Base(words[1]); strings.HasPrefix(base, ".") || strings.HasPrefix(base, "activate") {
				return nil, dirs, false
			}
		}
		return here, dirs, false
	case "git":
		return j.git(words, env, dirs, seen), dirs, false
	case "coswitch":
		return nil, dirs, len(words) > 1 && switches[words[1]]
	}
	if harmless[name] || len(words) == 2 && asksOnly[words[1]] {
		return nil, dirs, false
	}
	return here, dirs, false
}

// into is where cd or pushd with these arguments goes, when the line says.
func into(name string, args []string) (string, bool) {
	for len(args) > 0 && len(args[0]) > 1 && args[0][0] == '-' {
		end := args[0] == "--"
		args = args[1:]
		if end {
			break
		}
	}
	switch {
	case len(args) == 0:
		return "~", name == "cd"
	case args[0] == "" || args[0] == "-" || args[0][0] == '+':
		return "", false
	}
	return args[0], true
}

// Git is a git command taken apart: the options before the word, the word, and what follows it.
func Git(words []string) (before []string, verb string, after []string) {
	i := 1
	for i < len(words) && strings.HasPrefix(words[i], "-") {
		switch words[i] {
		case "-C", "-c", "--git-dir", "--work-tree", "--namespace", "--config-env":
			i++
		}
		i++
	}
	if i >= len(words) {
		return words[1:], "", nil
	}
	return words[1:i], words[i], words[i+1:]
}

func (j *Judge) git(words, env, dirs []string, seen map[string]bool) []Command {
	before, verb, after := Git(words)
	from := dirs
	for i := 0; i+1 < len(before); i++ {
		if before[i] == "-C" {
			dirs = append(slices.Clone(dirs), before[i+1])
		}
	}
	if !gitOwn[verb] && verb != "" && j.GitAlias != nil && !seen["git "+verb] {
		alias := j.GitAlias(dirs, verb)
		if shell, ok := strings.CutPrefix(alias, "!"); ok {
			seen["git "+verb] = true
			found, _ := j.line(shell, dirs, seen)
			delete(seen, "git "+verb)
			return found
		}
		if opened := fields(alias); len(opened) > 0 {
			seen["git "+verb] = true
			found := j.git(slices.Concat(words[:1], before, opened, after), env, from, seen)
			delete(seen, "git "+verb)
			return found
		}
		return nil
	}
	if !commits[verb] {
		return nil
	}
	var short bool
	for _, a := range after {
		if a == "--" {
			break
		}
		switch a {
		case "--abort", "--quit", "--dry-run", "--help", "-h":
			return nil
		}
		short = short || stopsShort[verb][a]
	}
	// A pull that rebases writes commits again, whatever else it was told.
	if short && !(verb == "pull" && slices.ContainsFunc(after, rebases.MatchString)) {
		return nil
	}
	// Only a tag with a message carries an address; listing, deleting and plain tags do not.
	if verb == "tag" && !slices.ContainsFunc(after, tagsMessage.MatchString) {
		return nil
	}
	return []Command{{Words: words, Env: env, Dirs: dirs, Commit: true}}
}
