package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/hold"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/safefile"
)

const holdWire = "coswitch-hold-1"

func (a *app) holdCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hold",
		Short: "Ask before running a command with another context's settings",
		Long: `With hold on, a command that would use the wrong settings for its folder
can wait for your answer. Press its context's number to switch and run it,
r to run it as it is, or esc or ctrl-c to leave it unrun.

Hold starts off. It works in interactive zsh and bash. Hold off stops it
in all your open terminals.`,
		Example: "  coswitch hold on",
	}
	cmd.AddCommand(
		&cobra.Command{
			Use: "on", Short: "Turn on hold for your interactive terminals", Example: "  coswitch hold on", Args: cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error { return a.holdOn() },
		},
		&cobra.Command{
			Use: "off", Short: "Turn off hold in all your open terminals", Example: "  coswitch hold off", Args: cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error { return a.holdOff() },
		},
		&cobra.Command{
			Use: "places", Hidden: true, Args: cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error {
				if !a.holdReady() {
					return nil
				}
				if err := a.writeHoldPlaces(); err != nil {
					return err
				}
				_, err := fmt.Fprint(a.stdout, holdWire+"\x00")
				return err
			},
		},
		&cobra.Command{
			Use: "ask", Hidden: true, Args: cobra.MinimumNArgs(3),
			RunE: func(cmd *cobra.Command, args []string) error {
				var packet string
				if a.holdReady() {
					ctx, cancel := context.WithTimeout(cmd.Context(), 1600*time.Millisecond)
					defer cancel()
					var err error
					if packet, err = a.holdAsk(ctx, cmd.InOrStdin(), args); err != nil {
						return err
					}
				}
				// The NUL says this is the whole answer, also when it is that the line may run.
				_, err := fmt.Fprint(a.stdout, packet+"\x00")
				return err
			},
		},
		&cobra.Command{
			Use: "switch", Hidden: true, Args: cobra.ExactArgs(2),
			RunE: func(_ *cobra.Command, args []string) error {
				if !a.holdReady() {
					return exitError(1)
				}
				if a.holdRevision() != args[1] {
					return fmt.Errorf("contexts changed while the line was waiting; run the command again")
				}
				if err := a.load(); err != nil {
					return err
				}
				if a.holdRevision() != args[1] {
					return fmt.Errorf("contexts changed while the line was waiting; run the command again")
				}
				if a.cfg.Contexts[args[0]] == nil {
					return fmt.Errorf("context %q is no longer saved; the command did not run", args[0])
				}
				// The original line may contain a cd or git -C. Run it from where it was typed.
				return a.useIn(args[0], nil, "", nil, false)
			},
		},
	)
	return cmd
}

func (a *app) holdMarker() string { return filepath.Join(a.world.StateDir, "hold-enabled") }

func (a *app) holdReady() bool {
	if os.Getenv("COSWITCH_HOLD_SHELL") != "1" || os.Getenv("in_coswitch_run") != "" || os.Getenv("in_coswitch_plugin") != "" {
		return false
	}
	_, err := os.Stat(a.holdMarker())
	return err == nil
}

func (a *app) holdOn() error {
	if err := plugins.CannotSwitch(); err != nil {
		return err
	}
	if err := a.writeHoldPlaces(); err != nil {
		return err
	}
	if err := safefile.Write(a.holdMarker(), nil, 0600); err != nil {
		return fmt.Errorf("turn on hold: %w", err)
	}
	if len(a.holdPlaces()) > 0 {
		a.say("Hold is on. A command can wait when this terminal and its folder disagree.")
	} else {
		a.say("Hold is on, but no context has a folder yet, so all it can catch is a commit in a repository " +
			"whose commits carry another context's address. Give a context its folder with `coswitch edit`, " +
			"as in folder: ~/bakery")
	}
	if os.Getenv("COSWITCH_HOLD_SHELL") != "1" {
		if shell, err := shellName(); err == nil {
			a.say("To start hold in this terminal, run this once.")
			fmt.Fprintf(a.stderr, "  eval \"$(coswitch init %s)\"\n", shell)
		} else {
			a.say("Open a new zsh or Bash terminal to start hold.")
		}
	}
	return nil
}

func (a *app) holdOff() error {
	if err := plugins.CannotSwitch(); err != nil {
		return err
	}
	if err := os.Remove(a.holdMarker()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("turn off hold: %w", err)
	}
	a.say("Hold is off in all terminals.")
	return nil
}

func holdField(s string) bool { return !strings.ContainsAny(s, "\n\r\x00") }

func (a *app) holdPlaces() []hold.Place {
	var places []hold.Place
	for _, name := range a.cfg.Order {
		if !holdField(name) {
			continue
		}
		c, _, err := a.cfg.Resolve(name)
		if err != nil || c.Folder == "" {
			continue
		}
		folder := a.folderPath(c.Folder)
		if !filepath.IsAbs(folder) {
			continue
		}
		if dir := hold.Directory("", folder, a.home); dir != "" && holdField(dir) {
			places = append(places, hold.Place{Folder: dir, Name: name})
		}
	}
	return places
}

// writeHoldPlaces publishes one complete index. Its first line lets a shell reuse the rest.
func (a *app) writeHoldPlaces() error {
	path := os.Getenv("COSWITCH_CONFIG")
	if path == "" {
		path = filepath.Join(config.Dir(a.home), "config.yaml")
	}
	if !filepath.IsAbs(path) {
		pwd, err := os.Getwd()
		if err != nil {
			return err
		}
		path = pwd + "/" + path
	}
	if !holdField(path) {
		return fmt.Errorf("hold cannot read this contexts filename")
	}
	before, err := os.Stat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read contexts for hold: %w", err)
	}
	if err := a.load(); err != nil {
		return err
	}
	var index strings.Builder
	fmt.Fprintf(&index, "%s %d\n%s\n%t\n%t\n", holdWire, time.Now().UnixNano(), path, before != nil, len(a.cfg.Order) > 0)
	for _, place := range a.holdPlaces() {
		fmt.Fprintf(&index, "%s\n%s\n", place.Folder, place.Name)
	}
	after, err := os.Stat(path)
	if before == nil && !errors.Is(err, os.ErrNotExist) ||
		before != nil && (err != nil || !os.SameFile(before, after) || before.ModTime() != after.ModTime() || before.Size() != after.Size()) {
		return fmt.Errorf("contexts changed while hold read them")
	}
	if err := safefile.Write(filepath.Join(a.world.StateDir, "places"), []byte(index.String()), 0600); err != nil {
		return fmt.Errorf("keep folders for hold: %w", err)
	}
	return nil
}

func (a *app) holdRevision() string {
	info, err := os.Stat(config.DefaultPath(a.home))
	if err != nil {
		return ""
	}
	stat := info.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%d-%d-%d-%d", stat.Dev, stat.Ino, info.Size(), info.ModTime().UnixNano())
}

// holdAsk is what the shell shows in the place of the line it reads from in, "" when the line may run.
func (a *app) holdAsk(ctx context.Context, in io.Reader, args []string) (string, error) {
	// The line and aliases can contain secrets. They arrive by pipe and are never echoed.
	const maxInput = 256 << 10
	b, err := io.ReadAll(io.LimitReader(in, maxInput+1))
	if err != nil || len(b) > maxInput {
		return "", err
	}
	line, aliases := string(b), map[string]string{}
	if at := bytes.IndexByte(b, 0); at >= 0 {
		line = string(b[:at])
		words := strings.Split(string(b[at+1:]), "\x00")
		for i := 0; i+1 < len(words); i += 2 {
			aliases[words[i]] = words[i+1]
		}
	}
	width, _ := strconv.Atoi(args[1])
	width = min(width, 400)
	on := a.state.Context
	where, err := os.Getwd()
	if err != nil {
		return "", err
	}
	where = hold.Directory("", where, a.home)
	if where == "" {
		return "", nil
	}
	revision := a.holdRevision()
	if revision == "" {
		return "", nil
	}
	answer := a.judgeHold(ctx, where, on, line, args[0] == "zsh", aliases, args[3:])
	if answer == nil || !a.holdReady() || a.holdRevision() != revision {
		return "", nil
	}
	if answer.unchecked != "" {
		return holdWire + " unchecked\n" + answer.unchecked, nil
	}
	if ctx.Err() != nil {
		return "", nil
	}
	// A choice name travels through the same masked output as the question.
	// Keep its exact spelling or leave that choice out.
	answer.message.Rows = slices.DeleteFunc(answer.message.Rows, func(row hold.Row) bool {
		return plugins.HideInText(row.Name) != row.Name
	})
	if len(answer.message.Rows)+len(answer.message.Cannot) == 0 {
		return "", nil
	}
	answer.message.First = a.firstTime("hold")
	var packet strings.Builder
	fmt.Fprintf(&packet, "%s\n%s\n%s\n%d\n", holdWire, answer.key, revision, len(answer.message.Rows))
	for _, row := range answer.message.Rows {
		fmt.Fprintln(&packet, row.Name)
	}
	packet.WriteString(answer.message.Text(width, args[2] == "color"))
	return packet.String(), nil
}
