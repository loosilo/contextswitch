package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"unicode"

	"github.com/loosilo/contextswitch/internal/hold"
)

func (a *app) newGit(ctx context.Context, p newPrompt, dir string) (string, error) {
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
	inside, err := holdGit(ctx, dir, env, nil, "rev-parse", "--is-inside-work-tree")
	if err != nil || inside != "true" {
		return "", nil
	}
	ident, err := holdGit(ctx, dir, env, nil, "var", "GIT_AUTHOR_IDENT")
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return "", errors.New("could not read the address git uses here; run git var GIT_AUTHOR_IDENT")
	}
	now := holdAddress(ident)
	me, _, _ := strings.Cut(ident, " <")
	out, err := holdGit(ctx, dir, env, nil, "log", "-500", "--no-show-signature", "--format=%ae%x09%an")
	if err != nil {
		// An unborn branch has no log. Other failures must not make Enter accept the current address.
		if _, headErr := holdGit(ctx, dir, env, nil, "rev-parse", "--verify", "--quiet", "HEAD"); !errors.As(headErr, &exit) || exit.ExitCode() != 1 {
			return "", errors.New("could not read recent commits here; run git log")
		}
	}
	var log []hold.Logged
	for _, line := range strings.Split(out, "\n") {
		if address, author, ok := strings.Cut(line, "\t"); ok && newEmail(address) {
			log = append(log, hold.Logged{Address: address, Author: cleanPromptText(author)})
		}
	}
	if !newEmail(now) {
		now = ""
	}
	choices := hold.Choices(log, me, now)
	question := "Git address for commits here [Enter to leave it out]: "
	if now != "" {
		question = fmt.Sprintf("Git address for commits here [%s]: ", now)
	}
	if len(choices) > 0 {
		p.say("Git address for commits here")
		for i, choice := range choices {
			p.say(fmt.Sprintf("  %d  %s", i+1, choice.Address))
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
		if answer == "" && len(choices) == 0 {
			return now, nil
		}
		if n, err := strconv.Atoi(answer); err == nil && n > 0 && n <= len(choices) {
			return choices[n-1].Address, nil
		}
		if newEmail(answer) {
			return answer, nil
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
