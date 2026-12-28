package cli

import (
	"bufio"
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
	"golang.org/x/sys/unix"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/hold"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/safefile"
)

const holdWire = "coswitch-hold-1"

func (a *app) holdCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hold",
		Short: "Ask before a commit or command goes out with the wrong settings",
		Long: `A line that would use another context's settings for its folder can wait for
your answer. Press a context's number to switch to it and run the line, r to
run it as it is, or esc or ctrl-c to leave it unrun.

  coswitch hold           say what waits now
  coswitch hold commits   commits: one that would carry another context's
                          email, in a context's folder. A new install starts
                          here
  coswitch hold on        commits, annotated tags, deploys and scripts
  coswitch hold off       nothing waits, also after an update or a new install

An update never turns it on: coswitch asks once, the next time you type a
command such as coswitch use in a new terminal, and Enter means no.

It works in interactive zsh and Bash. Bash does not catch a commit made by
` + "`cd other && git commit` or `git -C other commit`" + `.`,
		Example: "  coswitch hold",
		Args:    cobra.NoArgs,
		RunE:    func(_ *cobra.Command, _ []string) error { return a.holdStatus() },
	}
	cmd.AddCommand(
		&cobra.Command{
			Use: "on", Short: "Hold commits, deploys and scripts", Example: "  coswitch hold on", Args: cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error { return a.holdTurnOn(holdAll) },
		},
		&cobra.Command{
			Use: "commits", Short: "Hold commits only", Example: "  coswitch hold commits", Args: cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error { return a.holdTurnOn(holdCommits) },
		},
		&cobra.Command{
			Use: "off", Short: "Hold nothing, in all your open terminals", Example: "  coswitch hold off", Args: cobra.NoArgs,
			RunE: func(_ *cobra.Command, _ []string) error { return a.holdOff() },
		},
		// The shell function calls this after a command somebody typed, while nothing was ever chosen.
		&cobra.Command{
			Use: "offer", Hidden: true, DisableFlagParsing: true, Args: cobra.ArbitraryArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				if a.asksAboutHold(args) && !waiting(os.Stdin) {
					a.askAboutHold(cmd.InOrStdin())
				}
				return nil
			},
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

// What hold waits for is the word on a file's first line. No file is nobody having chosen, so nothing
// waits. An empty one is what `hold on` wrote before there was a choice.
const (
	holdNothing = "off"
	holdCommits = "commits"
	holdAll     = "all"
)

func (a *app) holdMarker() string { return filepath.Join(a.world.StateDir, "hold-enabled") }

// holdMode is what was chosen, "" for nothing yet. A file that cannot be read holds nothing, and counts
// as a choice: nobody is asked again over it.
func (a *app) holdMode() string {
	b, err := os.ReadFile(a.holdMarker())
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		return holdNothing
	}
	word, _, _ := strings.Cut(string(b), "\n")
	switch word = strings.TrimSpace(word); word {
	case holdNothing, holdCommits:
		return word
	}
	return holdAll
}

func (a *app) holdReady() bool {
	if os.Getenv("COSWITCH_HOLD_SHELL") != "1" || os.Getenv("in_coswitch_run") != "" || os.Getenv("in_coswitch_plugin") != "" {
		return false
	}
	mode := a.holdMode()
	return mode == holdCommits || mode == holdAll
}

func (a *app) keepHold(mode string) error {
	defer a.lockHold()()
	return a.writeHold(mode)
}

func (a *app) writeHold(mode string) error {
	if err := safefile.Write(a.holdMarker(), []byte(mode+"\n"), 0600); err != nil {
		return fmt.Errorf("keep what hold waits for: %w", err)
	}
	return nil
}

// lockHold makes a change of the choice, and the read before it, one step among terminals. Where the
// file cannot be locked the choice is still kept: hold off has to work everywhere.
func (a *app) lockHold() (unlock func()) {
	lock, err := os.OpenFile(a.holdMarker()+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return func() {}
	}
	_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)
	return func() { lock.Close() } // which unlocks it
}

// answerHold keeps the answer to the question, unless something was chosen while it waited.
func (a *app) answerHold(question, mode string) (kept bool, err error) {
	defer a.lockHold()()
	if b, err := os.ReadFile(a.holdMarker()); err != nil || string(b) != question {
		return false, nil
	}
	return true, a.writeHold(mode)
}

// holdTurnOn is `hold on` and `hold commits`.
func (a *app) holdTurnOn(mode string) error {
	if err := plugins.CannotSwitch(); err != nil {
		return err
	}
	if err := a.writeHoldPlaces(); err != nil {
		return err
	}
	if err := a.keepHold(mode); err != nil {
		return err
	}
	folders := len(a.holdPlaces()) > 0
	switch {
	case mode == holdCommits && folders:
		a.say("Hold is on for commits. One with another context's email can wait; nothing else does.")
	case mode == holdCommits:
		a.say("Hold is on for commits, but no context has a folder yet, so nothing waits. Give a context " +
			"its folder with `coswitch edit`, as in folder: ~/bakery")
	case folders:
		a.say("Hold is on. A command can wait when this terminal and its folder disagree.")
	default:
		a.say("Hold is on, but no context has a folder yet, so all it can catch is a commit in a repository " +
			"whose commits carry another context's address. Give a context its folder with `coswitch edit`, " +
			"as in folder: ~/bakery")
	}
	a.sayHowToStartHold()
	return nil
}

// sayHowToStartHold says what a terminal that was open before hold came needs.
func (a *app) sayHowToStartHold() {
	if os.Getenv("COSWITCH_HOLD_SHELL") == "1" {
		return
	}
	if shell, err := shellName(); err == nil {
		a.say("To start hold in this terminal, run this once.")
		fmt.Fprintf(a.stderr, "  eval \"$(coswitch init %s)\"\n", shell)
	} else {
		a.say("Open a new zsh or Bash terminal to start hold.")
	}
}

// holdStatus is `coswitch hold`: what waits now, and the words that change it.
func (a *app) holdStatus() error {
	mode := a.holdMode()
	var lines []string
	switch mode {
	case holdAll:
		lines = []string{"Hold is on: commits, deploys and scripts can wait.",
			"  coswitch hold commits   only commits", "  coswitch hold off       nothing"}
	case holdCommits:
		lines = []string{"Hold is on for commits: one with another context's email can wait.",
			"  coswitch hold on        deploys and scripts too", "  coswitch hold off       nothing"}
	default:
		lines = []string{"Hold is off: nothing waits.",
			"  coswitch hold commits   a commit with another context's email waits",
			"  coswitch hold on        deploys and scripts too"}
	}
	if _, err := fmt.Fprintln(a.stdout, strings.Join(lines, "\n")); err != nil {
		return err
	}
	if mode != holdCommits && mode != holdAll {
		return nil
	}
	if a.load() == nil && len(a.holdPlaces()) == 0 {
		a.say("No context has a folder yet. Give one with `coswitch edit`, as in folder: ~/bakery")
	}
	a.sayHowToStartHold()
	return nil
}

func (a *app) holdOff() error {
	if err := plugins.CannotSwitch(); err != nil {
		return err
	}
	if err := a.keepHold(holdNothing); err != nil {
		return err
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
	if err != nil {
		return "", err
	}
	if len(b) > maxInput {
		return holdUnchecked(false), nil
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
	commitsOnly := a.holdMode() == holdCommits
	answer := a.judgeHold(ctx, where, on, line, args[0] == "zsh", commitsOnly, aliases, args[3:])
	if answer == nil || !a.holdReady() {
		return "", nil
	}
	// An answer about contexts that have changed since, or one that came too late, is not asked about.
	if answer.unchecked || a.holdRevision() != revision || ctx.Err() != nil {
		return holdUnchecked(answer.commit), nil
	}
	// A choice name travels through the same masked output as the question.
	// Keep its exact spelling or leave that choice out.
	answer.message.Rows = slices.DeleteFunc(answer.message.Rows, func(row hold.Row) bool {
		return plugins.HideInText(row.Name) != row.Name
	})
	if len(answer.message.Rows)+len(answer.message.Cannot) == 0 {
		return "", nil
	}
	answer.message.First, answer.message.CommitsOnly = a.firstTime("hold"), commitsOnly
	var packet strings.Builder
	fmt.Fprintf(&packet, "%s\n%s\n%s\n%d\n", holdWire, answer.key, revision, len(answer.message.Rows))
	for _, row := range answer.message.Rows {
		fmt.Fprintln(&packet, row.Name)
	}
	packet.WriteString(answer.message.Text(width, args[2] == "color"))
	return packet.String(), nil
}

// holdUnchecked is the answer that has the shell say a line went unlooked at.
func holdUnchecked(commit bool) string {
	if commit {
		return holdWire + " unchecked"
	}
	return holdWire + " unchecked command"
}

// asksAboutHold says whether this is the moment to ask somebody who updated: nothing was chosen yet,
// they are at a terminal, what they typed was about contexts and is done, and they have contexts.
func (a *app) asksAboutHold(args []string) bool {
	if !a.terminalHere() || os.Getenv("in_coswitch_run") != "" || os.Getenv("in_coswitch_plugin") != "" ||
		a.holdMode() != "" || plugins.CannotSwitch() != nil {
		return false
	}
	if slices.ContainsFunc(args, func(arg string) bool {
		return slices.Contains([]string{"--json", "--help", "-h", "--version", "-v"}, arg)
	}) {
		return false
	}
	cmd, _, err := a.commands().Find(args)
	if err != nil {
		return false
	}
	switch cmd.CommandPath() {
	case "coswitch", "coswitch use", "coswitch lane", "coswitch take", "coswitch set", "coswitch reset",
		"coswitch save", "coswitch back", "coswitch off", "coswitch show", "coswitch list", "coswitch diff",
		"coswitch history", "coswitch doctor", "coswitch edit":
	default:
		return false
	}
	return a.load() == nil && len(a.cfg.Order) > 0
}

// waiting says that there is input nobody has read yet: lines pasted or typed ahead. The question
// would take the next of them for its answer, so it is left for a quieter moment.
func waiting(in *os.File) bool {
	fds := []unix.PollFd{{Fd: int32(in.Fd()), Events: unix.POLLIN}}
	n, err := unix.Poll(fds, 0)
	return err == nil && n > 0
}

// askAboutHold asks the one question after an update. The answer no is kept before the question, so
// that a closed window or ctrl-c never brings it back. The line under it says whose question is open.
func (a *app) askAboutHold(in io.Reader) {
	marker := a.holdMarker()
	if err := os.MkdirAll(filepath.Dir(marker), 0700); err != nil {
		return
	}
	file, err := os.OpenFile(marker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return // somebody else is asking, or it cannot be kept and would be asked every time
	}
	question := fmt.Sprintf("%s\nasked by %d\n", holdNothing, os.Getpid())
	_, err = file.WriteString(question)
	if closed := file.Close(); err != nil || closed != nil {
		_ = os.Remove(marker) // half a word would read as everything held
		return
	}
	a.say("")
	a.say("coswitch can now ask before a commit goes out with another context's email.")
	fmt.Fprint(a.stderr, "Turn that on? [y/N] ")
	line, _ := bufio.NewReader(in).ReadString('\n') // no answer is no
	if !strings.HasSuffix(line, "\n") {
		fmt.Fprintln(a.stderr)
	}
	mode := holdNothing
	if answer := strings.ToLower(strings.TrimSpace(line)); answer == "y" || answer == "yes" {
		mode = holdCommits
		if err := a.writeHoldPlaces(); err != nil {
			a.say("coswitch: " + err.Error())
			return
		}
	}
	switch kept, err := a.answerHold(question, mode); {
	case err != nil:
		a.say("coswitch: " + err.Error())
	case !kept:
		a.say("Hold was changed while this question waited, so the answer changes nothing. coswitch hold says what waits.")
	case mode == holdCommits:
		a.say("On for commits. coswitch hold off stops it; coswitch hold on adds deploys and scripts.")
	default:
		a.say("Left off, and not asked again. To turn it on later: coswitch hold commits")
	}
}
