// `coswitch init`: what it asks and says. init_lines.go adds the lines a shell's startup files need
// and takes them out, init_contexts.go is --contexts, and prompt.go is whose prompt it is.
package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
	"github.com/spf13/cobra"
)

// fromInstaller is set by install.sh. The line on the front page restarts the shell after it, so this
// terminal has coswitch as soon as the lines are in, and nobody has read any documentation yet.
const fromInstaller = "COSWITCH_FROM_INSTALLER"

var errShellUnset = errors.New("$SHELL is not set, so coswitch cannot tell which shell this is")

var errNoAnswer = errors.New("confirmation was not read; run it again in a terminal and answer the prompt")

// shellHint adds the repair to errShellUnset where nothing else prints one (doctor prints its own).
func shellHint(err error) error {
	if errors.Is(err, errShellUnset) {
		return fmt.Errorf("%w\nrun this, or the same with /bin/bash, then try again:\n  export SHELL=/bin/zsh", err)
	}
	return err
}

func shellName() (string, error) {
	shell := os.Getenv("COSWITCH_SHELL")
	if shell == "" {
		shell = filepath.Base(os.Getenv("SHELL"))
		if os.Getenv("SHELL") == "" { // Base("") is ".", which reads as an unsupported shell
			return "", errShellUnset
		}
	}
	return shell, checkShell(shell)
}

func checkShell(shell string) error {
	if shell != "zsh" && shell != "bash" {
		return fmt.Errorf("shell %q is unsupported; use zsh or bash", shell)
	}
	return nil
}

func (a *app) initCmd() *cobra.Command {
	var uninstall, prompt bool
	var contexts string
	cmd := &cobra.Command{
		Use: "init [zsh|bash]", Short: "Set up this shell, or print its shell function",
		Long: `With no argument, set up zsh or bash, whichever you use: show the lines a new
terminal needs and the files they go in, and add them once you agree.

  the coswitch line   ~/.zshrc (ZDOTDIR when set) or ~/.bashrc
  a PATH line         the same file, when coswitch is not on PATH yet
  bash on a Mac       a line in your login file that loads ~/.bashrc

The coswitch line also gives Tab completion of commands and names. A completion
of your own stays; COSWITCH_TAB=off asks for none.

It also asks whether your prompt should show the context's name, unless you have
a prompt of your own. A coswitch line you wrote yourself counts and is kept.
With no terminal and no answer piped in, nothing changes.

Your contexts are in ~/.config/coswitch. --contexts keeps them in a folder you
name, and links to it from there. A file that exists is kept. --prompt adds the
name to your prompt without asking.

--uninstall removes the lines coswitch added; the function stays loaded until
the terminal closes. init zsh or init bash prints the function and writes
nothing. Nothing runs on cd.`,
		Example: "  coswitch init",
		Args:    cobra.MaximumNArgs(1), ValidArgs: []string{"zsh", "bash"},
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				if uninstall {
					return fmt.Errorf("--uninstall takes no shell argument; run coswitch init --uninstall")
				}
				if cmd.Flags().Changed("contexts") {
					return fmt.Errorf("--contexts takes no shell argument; run coswitch init --contexts FOLDER")
				}
				if err := checkShell(args[0]); err != nil {
					return err
				}
				code, err := terminal.Init(args[0])
				if err != nil {
					return err
				}
				if prompt || os.Getenv(initMode) == initWithPrompt {
					code += terminal.PromptCode(args[0])
				}
				_, err = fmt.Fprint(a.stdout, code)
				return err
			}
			if uninstall && (prompt || cmd.Flags().Changed("contexts")) {
				return fmt.Errorf("--uninstall goes alone; run coswitch init --uninstall")
			}
			shell, err := shellName()
			if err != nil {
				return shellHint(err)
			}
			if uninstall {
				return a.removeLines(shell)
			}
			fresh := a.startsNew() // before --contexts makes a folder of coswitch's own
			if cmd.Flags().Changed("contexts") {
				if err := a.chooseContexts(contexts); err != nil {
					return err
				}
			}
			return a.setUp(shell, fresh, prompt, cmd.InOrStdin())
		},
	}
	cmd.Flags().BoolVar(&uninstall, "uninstall", false, "remove the lines coswitch added")
	cmd.Flags().BoolVar(&prompt, "prompt", false, "show the context's name in your prompt")
	cmd.Flags().StringVar(&contexts, "contexts", "", "keep your contexts in this folder")
	return cmd
}

// setUp asks what has to be asked, shows every line before the yes that adds it, and says what
// happened. Running it again adds nothing that is there.
func (a *app) setUp(shell string, fresh, wantPrompt bool, stdin io.Reader) error {
	s, err := a.readSetup(shell)
	if err != nil {
		return err
	}
	installer := os.Getenv(fromInstaller) != ""
	in := bufio.NewReader(stdin)
	// Without a terminal, only an answer that was piped in is one: nothing is asked of nobody.
	terminalHere := a.terminalHere()
	canAsk := terminalHere
	if !canAsk {
		_, peekErr := in.Peek(1)
		canAsk = peekErr == nil
	}

	prompt, declinedPrompt := wantPrompt, false
	own := a.promptOwner(shell) != noPrompt
	switch {
	case own && (s.present == 0 && terminalHere || wantPrompt):
		prompt = false
		a.say("")
		a.say("You have a prompt of your own, and it stays as it is.")
		a.say("`coswitch doctor` shows the line that would add a context's name to it.")
	case wantPrompt && s.present > 0 && s.managed == 0 && !a.showsName(shell):
		a.say("Your coswitch line in " + a.short(a.rcPath(shell)) + " is one you wrote. Put " + initMode + "=" + initWithPrompt + " before coswitch inside that line.")
	case !wantPrompt && s.present == 0 && terminalHere:
		a.say("")
		prompt, err = a.yes(in, "When a terminal is switched to client-a, show it in the prompt: [client-a] ~ %?")
		if err != nil {
			return err
		}
		declinedPrompt = !prompt
	}

	changes := a.changes(s, prompt)
	if len(changes) == 0 {
		if s.present > 0 {
			if installer { // apart from what the installer said, like every other block
				a.say("")
			}
			fmt.Fprintf(a.stderr, "%s: coswitch line already present\n", a.short(a.rcPath(shell)))
		}
		return a.finished(s, installer, nil, prompt, false, false)
	}
	a.showChanges(changes)
	again := a.howToRunAgain(s)
	if wantPrompt && prompt { // without it, init over its own line asks nothing
		again += " --prompt"
	}
	for _, c := range changes {
		if c.file.readOnly {
			return fmt.Errorf("%s is read-only; add the lines above to it with your dotfile manager", c.name)
		}
	}
	if !canAsk {
		a.say("Nothing was changed. To set this up, run this in a terminal: " + again)
		return errNoAnswer
	}
	question := "Add it?"
	switch {
	case len(changes) > 1:
		question = "Add both?"
	case changes[0].replaces:
		question = "Change it?"
	}
	ok, err := a.yes(in, question)
	if err != nil {
		return err
	}
	if !ok {
		a.say("")
		a.say("Nothing was added. To be asked again: " + again)
		if installer {
			a.say("")
		}
		return nil
	}
	if err := a.writeChanges(changes); err != nil {
		return err
	}
	return a.finished(s, installer, changes, prompt, declinedPrompt, fresh && a.startHolding())
}

// startsNew says that nothing of coswitch is on this machine: no line of it in either shell's startup
// file, no file of contexts, and nothing an earlier run kept. Only such a set-up starts with commits
// held. Anybody else chose nothing yet, and is asked.
func (a *app) startsNew() bool {
	for _, shell := range []string{"zsh", "bash"} {
		s, err := a.readSetup(shell)
		if err != nil || s.present > 0 {
			return false
		}
	}
	for _, path := range []string{config.DefaultPath(a.home), stateDir(a.home)} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return false
		}
	}
	return true
}

// startHolding keeps commits held for a new install, and says whether it did. A set-up does not fail
// over it.
func (a *app) startHolding() bool {
	if a.holdMode() != "" || plugins.CannotSwitch() != nil {
		return false
	}
	// Contexts that --contexts brought along are somebody's earlier work: they are asked.
	if cfg, err := config.Load(config.DefaultPath(a.home)); err == nil && len(cfg.Order) > 0 {
		return false
	}
	return a.keepHold(holdCommits) == nil
}

// finished says what happened and what to do next. changes is empty when everything was there, and
// prompt says that the line with the name in the prompt is what was asked for. holds says that this
// set-up started holding commits.
func (a *app) finished(s setup, installer bool, changes []change, prompt, declinedPrompt, holds bool) error {
	if a.terminalHere() {
		if err := a.ensureContextsFile(); err != nil {
			return err
		}
	}
	a.bashInitNote(s.shell)
	if !installer {
		for _, c := range changes {
			for _, line := range c.shown {
				fmt.Fprintf(a.stderr, "%s: added %s\n", c.name, line)
			}
		}
		if declinedPrompt {
			a.say("To add the name to your prompt later: coswitch init --prompt")
		}
		if holds {
			a.say(holdsLine)
		}
		a.say("Open a new terminal and type coswitch. If anything is off, coswitch doctor says what.")
		return nil
	}
	a.say("")
	if len(changes) > 0 {
		// True with the restart that ends the line on the page, and without it.
		a.say(`Added. If coswitch is not found here, type: exec "$SHELL"`)
		a.say("coswitch never switches by itself.")
		if holds {
			a.say(holdsLine)
		}
		if declinedPrompt {
			a.say("To add the name to your prompt later: coswitch init --prompt")
		}
	}
	// A set-up from before the installer asked about the name is told how to have it, not asked.
	told := s.present > 0 && !prompt && a.promptOwner(s.shell) == noPrompt && !a.showsName(s.shell)
	if told {
		if len(changes) > 0 {
			a.say("")
		}
		if s.managed > 0 {
			a.say("Your prompt can now show the context's name. To have it, type:")
			fmt.Fprintln(a.stderr, "  coswitch init --prompt")
		} else {
			a.say("Your prompt can now show the context's name. Put " + initMode + "=" + initWithPrompt +
				" before coswitch inside the line in " + a.short(a.rcPath(s.shell)) + ".")
		}
	}
	if len(changes) > 0 {
		a.firstContextNext()
	}
	if len(changes) > 0 || told {
		a.say("")
	}
	return nil
}

// holdsLine is what a new install is told, since Enter can now wait for an answer.
const holdsLine = "A commit with the wrong email can now wait and ask. To stop: coswitch hold off"

// firstContextNext ends a first install on the way to a first context: the form behind +, and, in a
// folder with a .env file, the command that makes one from it.
func (a *app) firstContextNext() {
	cfg, err := config.Load(config.DefaultPath(a.home))
	if err != nil || len(cfg.Order) > 0 {
		return
	}
	a.say("")
	a.say("Next, go to a folder you work in and type: coswitch")
	a.say("Press + to give that work a name and say what it needs.")
	if info, err := os.Stat(".env"); err == nil && info.Mode().IsRegular() {
		a.say("Or make one from the .env file here, with a name in place of NAME:")
		fmt.Fprintln(a.stderr, "  coswitch secret import .env -c NAME")
	}
}

// yes asks until it gets an answer: Enter is yes, and anything that is no answer is asked again.
func (a *app) yes(in *bufio.Reader, question string) (bool, error) {
	for {
		fmt.Fprint(a.stderr, a.folded(question+" [Y/n]")+" ")
		line, err := in.ReadString('\n')
		if err != nil && (!errors.Is(err, io.EOF) || strings.TrimSpace(line) == "") {
			fmt.Fprintln(a.stderr)
			return false, errNoAnswer
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "", "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
	}
}

// folded breaks a sentence between words to fit the terminal it is read on.
func (a *app) folded(text string) string {
	if a.width <= 0 {
		return text
	}
	return wrapWords(text, a.width)
}

func (a *app) say(text string) { fmt.Fprintln(a.stderr, a.folded(text)) }

// terminalHere says whether somebody is at a terminal to be asked.
func (a *app) terminalHere() bool {
	if a.interactive != nil {
		return a.interactive()
	}
	return isTerminal()
}

func (a *app) bashInitNote(shell string) {
	if shell == "bash" && !a.bashSourcesRC() {
		a.say("For bash login shells, " + a.short(a.bashLoginPath()) + " must source ~/.bashrc; if the function is missing, coswitch doctor prints the repair")
	}
}
