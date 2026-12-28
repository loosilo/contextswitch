package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/loosilo/contextswitch/internal/hold"
)

// newGitFacts is what git says of the folder. It is read before the first question, so that a git that
// cannot answer is told of while there are no answers to lose.
type newGitFacts struct {
	inside  bool
	now     string // the address git uses here
	choices []hold.Choice
}

// newGitLimit is far longer than the commit hook's: here somebody waits for one question, and to take a
// slow git for no git would save a context without the address that keeps their commits theirs.
var newGitLimit = 10 * time.Second

func (a *app) readNewGit(ctx context.Context, dir string) (newGitFacts, error) {
	var none newGitFacts
	// Restore only what coswitch changed, so a context for another folder cannot lend its address.
	base := a.state.BaseLookup(a.lookup)
	var env []string
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if !gitIdentityVariable(key) {
			env = append(env, entry)
		} else if value, ok := base(key); ok {
			env = append(env, key+"="+value)
		}
	}
	for key := range a.state.Base {
		if gitIdentityVariable(key) {
			if _, present := a.lookup(key); !present {
				if value, ok := base(key); ok {
					env = append(env, key+"="+value)
				}
			}
		}
	}
	env = append(env, "LC_ALL=C") // what git says is read below
	// Outside a repository git is not run: somebody without it must not be asked to install it.
	if _, err := exec.LookPath("git"); err != nil || os.Getenv("GIT_DIR") == "" && !inRepository(dir) {
		return none, nil
	}
	ctx, cancel := context.WithTimeout(ctx, newGitLimit)
	defer cancel()
	git := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir, cmd.Env, cmd.WaitDelay = dir, env, time.Second
		out, err := cmd.Output()
		if ctx.Err() != nil {
			return "", fmt.Errorf("git did not answer within %s here; nothing was saved\nrun git status to see why, then coswitch new again", newGitLimit)
		}
		return strings.TrimSpace(string(out)), err
	}
	var exit *exec.ExitError
	inside, err := git("rev-parse", "--is-inside-work-tree")
	if errors.As(err, &exit) {
		said := string(exit.Stderr)
		// The last two are what a Mac without developer tools says in git's place.
		for _, none := range []string{"not a git repository", "No developer tools", "invalid active developer path"} {
			if strings.Contains(said, none) {
				return newGitFacts{}, nil
			}
		}
		first, _, _ := strings.Cut(strings.TrimSpace(said), "\n")
		return none, fmt.Errorf("git could not read this folder: %s\nrun git status to see why, then coswitch new again; nothing was saved", cleanPromptText(strings.TrimPrefix(first, "fatal: ")))
	}
	if err != nil {
		return none, fmt.Errorf("run git: %w", err)
	}
	if inside != "true" {
		return none, nil
	}
	ident, err := git("var", "GIT_AUTHOR_IDENT")
	if err != nil && !errors.As(err, &exit) {
		return none, err
	}
	// An address counts however it is written: git records one without an @, and none at all.
	now := cleanPromptText(holdAddress(ident))
	me, _, _ := strings.Cut(ident, " <")
	out, err := git("log", "-500", "--no-show-signature", "--format=%ae%x00%an") // a tab before an empty address would be trimmed away
	if errors.As(err, &exit) {
		// An unborn branch has no log. Other failures must not make Enter accept the current address.
		if _, headErr := git("rev-parse", "--verify", "--quiet", "HEAD"); !errors.As(headErr, &exit) || exit.ExitCode() != 1 {
			return none, errors.New("could not read recent commits here; run git log")
		}
	} else if err != nil {
		return none, err
	}
	var log []hold.Logged
	for _, line := range strings.Split(out, "\n") {
		if address, author, ok := strings.Cut(line, "\x00"); ok {
			log = append(log, hold.Logged{Address: cleanPromptText(address), Author: cleanPromptText(author)})
		}
	}
	return newGitFacts{inside: true, now: now, choices: hold.Choices(log, me, now)}, nil
}

// inRepository says whether git would find a repository from dir: it looks for .git here and above.
func inRepository(dir string) bool {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
		if filepath.Dir(dir) == dir {
			return false
		}
		dir = filepath.Dir(dir)
	}
}

func askNewGit(p *newPrompt, git newGitFacts) (string, error) {
	if !git.inside {
		return "", nil
	}
	question := "Git address for commits here [Enter to leave it out]: "
	if git.now != "" {
		question = fmt.Sprintf("Git address for commits here [%s]: ", git.now)
	}
	var offered []string
	if len(git.choices) > 0 {
		p.say("Git address for commits here")
		for _, choice := range git.choices {
			// Git uses its own address where a context has none: an empty one is shown, not offered.
			if choice.Address == "" {
				p.say("  -  (no address)")
			} else {
				offered = append(offered, choice.Address)
				p.say(fmt.Sprintf("  %d  %s", len(offered), choice.Address))
			}
			p.say("     " + choice.Why)
		}
		question = "Choose a number or enter another address: "
	}
	for {
		answer, err := p.line(question, false)
		if err != nil {
			return "", err
		}
		answer = strings.TrimSpace(answer)
		if answer == "" && len(git.choices) == 0 {
			return git.now, nil
		}
		if n, err := strconv.Atoi(answer); err == nil && n > 0 && n <= len(offered) {
			return offered[n-1], nil
		}
		if newEmail(answer) {
			return answer, nil
		}
		if answer != "" {
			from := ""
			if len(git.choices) > 0 {
				from = "a number from the list or "
			}
			p.say("Type " + from + "an address such as you@example.com.")
		}
	}
}

func gitIdentityVariable(key string) bool {
	return strings.HasPrefix(key, "GIT_AUTHOR_") || strings.HasPrefix(key, "GIT_COMMITTER_") || strings.HasPrefix(key, "GIT_CONFIG_")
}

func newEmail(address string) bool {
	left, right, ok := strings.Cut(address, "@")
	return ok && left != "" && right != "" &&
		!strings.ContainsAny(right, "@") &&
		strings.IndexFunc(address, func(r rune) bool {
			return unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune("<>=:/\\", r)
		}) < 0
}

func cleanPromptText(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
}
