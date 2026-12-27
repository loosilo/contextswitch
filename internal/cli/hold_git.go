package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/loosilo/contextswitch/internal/hold"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
)

func holdHistoryCommit(c hold.Command) bool {
	_, verb, _ := hold.Git(c.Words)
	return verb == "commit"
}

func holdGit(ctx context.Context, dir string, environment []string, before []string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", slices.Concat(before, args)...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = dir, environment, 50*time.Millisecond
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

func holdAddress(ident string) string {
	i, j := strings.LastIndexByte(ident, '<'), strings.LastIndexByte(ident, '>')
	if i >= 0 && j > i {
		return ident[i+1 : j]
	}
	return ""
}

func holdGitAddress(ctx context.Context, dir string, command hold.Command, changes []terminal.Change) (string, bool) {
	before, verb, after := hold.Git(command.Words)
	var flags []string
	// The working directory already accounts for all git -C options.
	for i := 0; i < len(before); i++ {
		switch before[i] {
		case "-C":
			i++
		case "-c", "--git-dir", "--work-tree", "--namespace", "--config-env":
			if i+1 < len(before) {
				flags = append(flags, before[i], before[i+1])
				i++
			}
		default:
			flags = append(flags, before[i])
		}
	}
	if verb == "commit" {
		for i, arg := range after {
			switch {
			case arg == "--":
				after = nil
			case strings.HasPrefix(arg, "--author="):
				email := holdAddress(arg)
				return email, email != ""
			case arg == "--author" && i+1 < len(after):
				email := holdAddress(after[i+1])
				return email, email != ""
			}
			if after == nil {
				break
			}
		}
	}
	env := os.Environ()
	for _, c := range changes {
		if c.Internal {
			continue
		}
		prefix := c.Name + "="
		env = slices.DeleteFunc(env, func(s string) bool { return strings.HasPrefix(s, prefix) })
		if c.New != nil {
			env = append(env, prefix+*c.New)
		}
	}
	env = append(env, command.Env...)
	variable := "GIT_AUTHOR_IDENT"
	if verb != "commit" {
		variable = "GIT_COMMITTER_IDENT"
	}
	out, err := holdGit(ctx, dir, env, flags, "var", variable)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			why := string(exit.Stderr)
			return "", strings.Contains(why, "unable to auto-detect email address") || strings.Contains(why, "no email was given")
		}
		return "", false
	}
	email := holdAddress(out)
	return email, email != ""
}

func (a *app) holdCommit(ctx context.Context, m *hold.Message, command hold.Command, names []string, dir string) {
	now, known := holdGitAddress(ctx, dir, command, nil)
	if !known {
		return
	}
	if len(names) == 0 {
		out, err := holdGit(ctx, dir, nil, nil, "log", "-20", "--no-show-signature", "--format=%ae")
		if err != nil || out == "" {
			return
		}
		known := map[string]bool{}
		addresses := map[string]string{}
		for _, name := range a.cfg.Order {
			if !holdField(name) {
				continue
			}
			if address := a.holdEmail(name); address != "" {
				known[address], addresses[name] = true, address
			}
		}
		address, count, of, ok := hold.Outvoted(strings.Split(out, "\n"), now, known)
		if !ok {
			return
		}
		for _, name := range a.cfg.Order {
			if addresses[name] == address {
				names = append(names, name)
			}
		}
		m.Past = &hold.Past{Address: plugins.HideInText(address), Count: count, Of: of}
	}

	names = a.orderHoldNames(names)
	var rows []hold.Row
	var cannot []hold.Cannot // on the message only at the end: a later context can have the right address
	for _, name := range names {
		if ctx.Err() != nil {
			return
		}
		p, err := a.planHold(name)
		if err != nil {
			_, raw, unresolved := a.cfg.Resolve(name)
			if unresolved != nil || raw["git.email"] == "" {
				continue // it names no address, so it has no say about this commit
			}
			if a.holdEmail(name) == now {
				return
			}
			if len(cannot) < holdMostCannot {
				cannot = append(cannot, holdCannot(name, err))
			}
			continue
		}
		next, ok := holdGitAddress(ctx, dir, command, p.changes)
		if !ok || next == "" {
			continue
		}
		if next == now {
			if p.settings["git.email"] == "" {
				continue // it names no address, so it cannot say this one is right
			}
			return
		}
		if len(rows) < 9 {
			nextShown := plugins.HideInText(next)
			if p.sensitive("git.email") || slices.ContainsFunc(p.changes, func(c terminal.Change) bool {
				return c.Secret && (c.Name == "GIT_AUTHOR_EMAIL" || c.Name == "GIT_COMMITTER_EMAIL")
			}) {
				nextShown = mask
			}
			rows = append(rows, hold.Row{Name: name, Value: nextShown, Production: p.context.Confirm})
		}
	}
	m.Names, m.Rows, m.Cannot = names, rows, cannot
	m.Title = "The commit would be from:"
	m.Now = "nobody: git has no address"
	if now != "" {
		m.Now = plugins.HideInText(now)
		if a.state.HoldsSecret("GIT_AUTHOR_EMAIL") || a.state.HoldsSecret("GIT_COMMITTER_EMAIL") {
			m.Now = mask
		}
	}
}
