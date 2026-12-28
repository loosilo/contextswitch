package cli

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/hold"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/secret"
	"github.com/loosilo/contextswitch/internal/ui"
)

func (a *app) newCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "new",
		Short: "Name and switch to a context for this folder",
		Long: `Name a context for the current folder and switch this terminal to it. In a git
folder, choose the address for commits. Use variables from .env and keep any
possible secrets in the keychain. You can also type your own variables.

Enter takes the offered answers. When recent commits carry another address than
git would use here, choose one yourself. Ctrl-C leaves before saving.

In a script, use coswitch secret import .env -c NAME to make a context and
coswitch run NAME -- COMMAND to run something with its settings.`,
		Example: "  coswitch new    # start in a folder you work in",
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return a.newContext(cmd.Context()) },
	}
}

type newVariable struct {
	value          string
	secret, quoted bool // quoted: in single quotes, which are text
}

type newDraft struct {
	name, folder, email string
	dotenv              map[string]string
	quoted              map[string]bool
	typed               map[string]newVariable
	without             []string // left out of the draft: there is no keychain to keep them in
}

// leaving is the draft without these names.
func (d newDraft) leaving(names []string) newDraft {
	d.dotenv, d.typed = maps.Clone(d.dotenv), maps.Clone(d.typed)
	for _, name := range names {
		delete(d.dotenv, name)
		delete(d.typed, name)
	}
	return d
}

var newName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
var notName = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

// envName is how a variable of the terminal is mostly written; a password rarely holds a $ before one.
var envName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]+$`)

func (a *app) newContext(ctx context.Context) error {
	if !isTerminal() {
		return errors.New("new needs a terminal to answer its questions\nin a script, use `coswitch secret import .env -c NAME` and `coswitch run NAME -- COMMAND`")
	}
	if !inShell() {
		return a.needShell()
	}
	if err := a.load(); err != nil {
		return err
	}
	dir, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("read the current folder: %w", err)
	}
	dir = hold.Directory("", dir, a.home)
	if dir == "" || !holdField(dir) {
		return errors.New("the current folder could not be used; go to a folder you work in and run coswitch new")
	}
	if sameDir(dir, a.home) {
		return errors.New("this is your home folder; go to a folder you work in and run coswitch new there")
	}
	git, err := a.readNewGit(ctx, dir)
	if err != nil {
		return err
	}
	draft, err := a.askNew(dir, git)
	if err != nil {
		return err
	}
	// Reload after the questions to keep other contexts added or edited while they were open.
	revision := a.holdRevision()
	cfg, err := config.Load(a.cfg.Path)
	if err != nil {
		return err
	}
	if cfg.Contexts[draft.name] != nil {
		return fmt.Errorf("%s was saved in another terminal; run coswitch new and choose another name", draft.name)
	}
	im, err := a.prepareNew(cfg, draft)
	if err != nil {
		return err
	}
	if why := unenterable(dir); why != "" {
		return fmt.Errorf("%s %s; nothing was saved", a.short(dir), why)
	}
	if err := im.saveNew(revision); err != nil {
		return err
	}
	a.cfg = im.a.cfg
	seeContexts(a.cfg)
	a.say("Saved " + draft.name + " in " + a.short(cfg.Path))
	// What may be a secret and is in the file all the same was never drawn, so the switch masks it too.
	for key, value := range a.cfg.Contexts[draft.name].Settings {
		if name, ok := strings.CutPrefix(key, "env."); ok && mayBeSecret(name, value) {
			a.reg.Replaced(key, value)
		}
	}
	if err := a.useIn(draft.name, nil, "", nil, true); !switched(err) {
		return fmt.Errorf("saved %s; this terminal did not switch: %w", draft.name, err)
	} else {
		return err
	}
}

func (a *app) askNew(dir string, git newGitFacts) (newDraft, error) {
	fd := int(os.Stdin.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return newDraft{}, fmt.Errorf("read answers from this terminal: %w", err)
	}
	// The terminal marks what is pasted, so that no pasted Enter ends the variables or saves.
	fmt.Fprint(a.stderr, "\x1b[?2004h")
	draft, askErr := a.newQuestions(dir, git, &newPrompt{in: bufio.NewReader(os.Stdin), out: a.stderr, width: max(20, a.width)})
	fmt.Fprint(a.stderr, "\x1b[?2004l")
	if err := term.Restore(fd, state); err != nil && askErr == nil {
		return newDraft{}, fmt.Errorf("restore this terminal before saving: %w", err)
	}
	return draft, askErr
}

func (a *app) newQuestions(dir string, git newGitFacts, p *newPrompt) (newDraft, error) {
	draft := newDraft{folder: a.short(dir)}
	p.say("A context for " + cleanPromptText(draft.folder))
	p.say("")
	folder, names := hold.At(a.holdPlaces(), dir)
	if folder == dir {
		p.say("This folder already belongs to " + cleanPromptText(strings.Join(names, ", ")) + ". It can have several contexts.")
	} else if folder != "" {
		p.say("This is inside " + cleanPromptText(a.short(folder)) + ", the folder for " + cleanPromptText(strings.Join(names, ", ")) + ".")
	}
	offer := strings.TrimLeft(notName.ReplaceAllString(filepath.Base(dir), "-"), "._-")
	// The folder's own context is named above, so that its name is taken needs no second line.
	if folder == dir && slices.Contains(names, offer) || a.newNameTaken(p, offer, draft.folder) {
		offer = ""
	}
	question := "Name for this context: "
	if offer != "" {
		question = "Name [" + offer + "]: "
	}
	for {
		answer, err := p.line(question, false)
		if err != nil {
			return draft, err
		}
		name := strings.TrimSpace(answer)
		if name == "" {
			name = offer
		}
		if newName.MatchString(name) {
			if !a.newNameTaken(p, name, draft.folder) {
				draft.name = name
				break
			}
		} else {
			p.say("Use letters, digits, dots, hyphens or underscores. Start with a letter or digit.")
		}
		offer, question = "", "Another name: "
	}
	var err error
	draft.email, err = askNewGit(p, git)
	if err != nil {
		return draft, err
	}
	if err := a.newVariables(p, &draft, dir); err != nil {
		return draft, err
	}

	// Plan in memory with the same import rules as secret import. This touches neither
	// the contexts file nor the keychain. Names from .env are shown without values.
	cfg, err := config.Load(a.cfg.Path)
	if err != nil {
		return draft, err
	}
	if cfg.Contexts[draft.name] != nil {
		return draft, fmt.Errorf("%s was saved in another terminal; run coswitch new and choose another name", draft.name)
	}
	im, err := a.prepareNew(cfg, draft)
	if err != nil {
		return draft, err
	}
	p.say("")
	p.say(draft.name + ", ready to save")
	p.say("  folder  " + cleanPromptText(draft.folder))
	if draft.email != "" {
		p.say("  git  " + draft.email)
	}
	kept := keptAsWritten(draft, im)
	note := func(name string) string {
		if slices.Contains(kept, name) {
			return ", its $ not filled in"
		}
		return ""
	}
	settings := im.a.cfg.Contexts[draft.name].Settings
	for _, name := range sortedKeys(draft.dotenv) {
		if _, typed := draft.typed[name]; !typed {
			where := "from .env, written in the file"
			if settings["secrets."+name] != "" {
				where = "in your keychain"
			} else if _, ok := settings["env."+name]; !ok {
				where = "left out"
			}
			p.say("  " + name + "  " + where + note(name))
		}
	}
	for _, name := range draft.without {
		if _, typed := draft.typed[name]; !typed {
			p.say("  " + name + "  left out: no keychain here")
		}
	}
	for _, name := range sortedKeys(draft.typed) {
		v := draft.typed[name]
		shown := v.value
		switch {
		case v.secret:
			shown = "in your keychain"
		case mayBeSecret(name, v.value):
			shown = mask + "  in the file, readable"
		case v.value == "":
			shown = "(empty)"
		}
		p.say("  " + name + "  " + shown + note(name))
	}
	p.say("File  " + cleanPromptText(a.short(cfg.Path)))
	save, err := p.sure("Save and switch this terminal?")
	if err == nil && !save {
		p.say("Nothing was saved.")
		err = exitError(2)
	}
	return draft, err
}

func (a *app) newNameTaken(p *newPrompt, name, folder string) bool {
	if a.cfg.Contexts[name] == nil {
		return false
	}
	c, _, err := a.cfg.Resolve(name)
	if err == nil && c.Folder == "" {
		p.say(name + " is already a context with no folder. To give it this folder, leave with ctrl-c and run")
		p.say("  coswitch folder " + name + " " + a.shellPath(a.folderPath(folder)))
	} else if err == nil {
		p.say(name + " is already the name for " + cleanPromptText(c.Folder) + ".")
	} else {
		p.say(name + " is already a context.")
	}
	return true
}

func (a *app) newVariables(p *newPrompt, d *newDraft, dir string) error {
	p.say("")
	values, quoted, err := readNewDotenv(dir)
	_, author := values["GIT_AUTHOR_EMAIL"]
	_, committer := values["GIT_COMMITTER_EMAIL"]
	if d.email != "" && (author || committer) {
		delete(values, "GIT_AUTHOR_EMAIL")
		delete(values, "GIT_COMMITTER_EMAIL")
		p.say("The git address above sets GIT_AUTHOR_EMAIL and GIT_COMMITTER_EMAIL.")
	}
	switch {
	case err != nil:
		p.say(".env could not be read: " + cleanPromptText(strings.ReplaceAll(err.Error(), filepath.Join(dir, ".env"), ".env")))
	case len(values) > 0:
		p.say("Found .env with " + strings.Join(sortedKeys(values), ", ") + ".")
		p.say("Enter uses .env. Type skip to leave it out.")
	}
	p.say("Add variables one per line, like APP_MODE=staging.")
	p.say("Enter on an empty line when done.")
	d.typed = map[string]newVariable{}
	told := map[string]bool{}
	var drop []string // what Enter leaves out, once it has been said
	for {
		line, err := p.line("  ", true)
		if err != nil {
			return err
		}
		line = strings.TrimSpace(line)
		if line == "" && !p.byHand {
			continue // a blank line of what was pasted
		}
		if line == "" {
			d.dotenv, d.quoted = values, quoted
			if drop != nil {
				*d = d.leaving(drop)
				values, d.without = d.dotenv, append(d.without, drop...)
			}
			notes, need, err := a.unfinished(*d, told)
			drop = need
			if err != nil || len(notes) == 0 {
				return err
			}
			for _, note := range notes {
				p.say(note)
			}
			continue
		}
		drop = nil
		if line == "skip" && len(values) > 0 {
			values, quoted = nil, nil
			p.say("Leaving .env out.")
			continue
		}
		name, written, ok := assignment(line)
		if !ok {
			name = strings.TrimSpace(line)
			if !plugins.IsVariable(name) {
				p.say("Use NAME=value, like APP_MODE=staging.")
				continue
			}
			written, err = p.line(name+"=", true)
			if err != nil {
				return err
			}
		}
		if d.email != "" && (name == "GIT_AUTHOR_EMAIL" || name == "GIT_COMMITTER_EMAIL") {
			p.say(name + " comes from the git address above.")
			continue
		}
		v := newVariable{value: dotenvValue(written), quoted: strings.HasPrefix(strings.TrimSpace(written), "'")}
		if name == "PATH" {
			if why := pathLeftOut(v.value, v.quoted); why != "" {
				p.say(why)
				continue
			}
		} else if ui.HoldsSecret(name, v.value) {
			plugins.Seen("password", v.value)
			// What was pasted behind this line is more variables, not the answer: take the one Enter gives.
			if v.secret = p.pasted(); v.secret {
				p.say(name + " goes to your keychain.")
			} else if v.secret, err = p.yes("Keep " + name + " in your keychain?"); err != nil {
				return err
			}
		}
		d.typed[name] = v
		p.say("Add another variable, or press Enter.")
	}
}

// mayBeSecret says whether a typed value may be a secret, and so is never drawn.
func mayBeSecret(name, value string) bool {
	if name == "PATH" {
		return ui.PathHoldsSecret(value)
	}
	return ui.HoldsSecret(name, value)
}

// pathLeftOut is why a PATH is not written in the file, or "" for one that is. It never quotes it.
func pathLeftOut(value string, quoted bool) string {
	if _, ok := ownPath(value, quoted); !ok {
		return "PATH is left out: without $PATH in it, or with another $, this terminal would lose its programs."
	}
	if ui.PathHoldsSecret(value) {
		return "PATH is left out: a part of it reads like a secret, and the file would keep it as plain text."
	}
	return ""
}

// ownPath is a PATH as the config writes it, with the terminal's own in it for coswitch to fill in. It is
// not ok for one that would leave that out: a switch would take the terminal's programs from it.
func ownPath(value string, quoted bool) (string, bool) {
	own, other := false, false
	form := wholeReference.ReplaceAllStringFunc(value, func(ref string) string {
		m := wholeReference.FindStringSubmatch(ref)
		name := m[1] + m[2]
		own = own || name == "PATH"
		other = other || name != "PATH" && name != "HOME"
		return "${" + name + "}"
	})
	left := wholeReference.ReplaceAllString(value, "")
	return form, own && !other && !quoted && !strings.Contains(left, "$")
}

// unfinished is what to say before the variables are done. What .env uses and nothing sets is asked for
// until it is typed or .env is left out; each value that will not come out as it may be meant is said once.
// need are the names that cannot be had here without a keychain: Enter leaves them out.
func (a *app) unfinished(d newDraft, told map[string]bool) (notes, need []string, err error) {
	prepare := func(d newDraft) (*envImport, error) {
		cfg, err := config.Load(a.cfg.Path)
		if err != nil {
			return nil, err
		}
		return a.prepareNew(cfg, d)
	}
	im, err := prepare(d)
	if err != nil {
		return nil, nil, err
	}
	if len(im.values) > 0 {
		store, err := im.open()
		if err == nil {
			// secret-tool opens with no Secret Service running: only a read tells.
			if _, err = store.Get(im.values[0].item); errors.Is(err, secret.ErrNotFound) {
				err = nil
			}
		}
		if err != nil {
			if need, err = needsKeychain(d, prepare); err != nil {
				return nil, nil, err
			}
			return keychainNote(d, need, told), need, nil
		}
	}
	if path, ok := d.dotenv["PATH"]; ok && !told["PATH"] {
		if why := pathLeftOut(path, d.quoted["PATH"]); why != "" {
			if _, set := im.a.cfg.Contexts[d.name].Settings["env.PATH"]; !set { // one typed by hand takes its place
				told["PATH"] = true
				notes = append(notes, why+" Press Enter to go on.")
			}
		}
	}
	kept := slices.DeleteFunc(keptAsWritten(d, im), func(name string) bool { return told[name] })
	for _, name := range kept {
		told[name] = true
		notes = append(notes, name+" keeps its $ as written: "+keptBecause(d, im, name))
	}
	if len(kept) > 0 {
		notes = append(notes, "Type NAME=value to give another value, or press Enter to go on.")
	}
	var needs, unsaid []string
	for _, name := range im.needy {
		for _, used := range im.lines[name].needs {
			// Inside what may be a secret, only a name that .env has a line for is surely a variable.
			if _, line := d.dotenv[used]; !line && mayHoldSecret(d, im, name) {
				unsaid = append(unsaid, name)
			} else {
				needs = append(needs, used)
			}
		}
	}
	slices.Sort(needs)
	needs = slices.Compact(needs)
	slices.Sort(unsaid)
	unsaid = slices.Compact(unsaid)
	if len(needs) > 0 {
		notes = append(notes, ".env uses "+strings.Join(needs, ", ")+" and does not set "+plural(len(needs), "it", "them")+".",
			"Type "+strings.Join(needs, "=value, ")+"=value, or skip to leave .env out.")
	}
	if len(unsaid) > 0 {
		notes = append(notes, strings.Join(unsaid, ", ")+plural(len(unsaid), " uses", " use")+" a variable that .env does not set.",
			"Look at the line, then type that variable as NAME=value, or skip to leave .env out.")
	}
	return notes, nil, nil
}

// needsKeychain are the names of a new context that cannot be had without a keychain: those it would keep
// there, and the lines of .env that use them.
func needsKeychain(d newDraft, prepare func(newDraft) (*envImport, error)) ([]string, error) {
	need := map[string]bool{}
	uses := func(value string) bool {
		return slices.ContainsFunc(wholeReference.FindAllStringSubmatch(value, -1), func(m []string) bool { return need[m[1]+m[2]] })
	}
	for {
		im, err := prepare(d.leaving(sortedKeys(need)))
		if err != nil || len(im.values) == 0 {
			return sortedKeys(need), err
		}
		for _, v := range im.values {
			need[v.name] = true
		}
		for again := true; again; {
			again = false
			for name, value := range d.dotenv {
				if _, typed := d.typed[name]; !typed && !need[name] && !d.quoted[name] && uses(value) {
					need[name], again = true, true
				}
			}
		}
	}
}

// keychainNote says, in full the first time, what there is no keychain for.
func keychainNote(d newDraft, need []string, told map[string]bool) []string {
	names := strings.Join(need, ", ")
	if told["keychain"] {
		return []string{"Press Enter to go on without " + names + "."}
	}
	told["keychain"] = true
	why := "none can be used here"
	if runtime.GOOS == "linux" {
		if _, err := exec.LookPath("secret-tool"); err != nil {
			why = "secret-tool is not installed (libsecret-tools)"
		}
	}
	notes := []string{names + plural(len(need), " needs", " need") + " a keychain, and " + why + ".",
		"Press Enter to go on without " + plural(len(need), "it", "them") + ", or ctrl-c to leave."}
	if slices.ContainsFunc(need, func(name string) bool { _, typed := d.typed[name]; return typed }) {
		notes = append(notes, "To write what you typed in the file, type it again and answer n.")
	}
	return notes
}

// mayHoldSecret says whether a line of .env may be a secret. What follows a $ in it may then be a part
// of that, and is never said.
func mayHoldSecret(d newDraft, im *envImport, name string) bool {
	value := wholeReference.ReplaceAllString(d.dotenv[name], "x")
	// Judged as a web address: a database's without a sign-in or a query is no more secret than one.
	if _, rest, address := strings.Cut(value, "://"); address {
		value = "https://" + rest
	}
	line := im.lines[name]
	// The plan judged the value as written: one that goes to the keychain is a secret here too.
	kept := im.a.cfg.Contexts[d.name].Settings["secrets."+name] != ""
	return kept || line != nil && line.secret || plugins.LooksSecret(name) || ui.HoldsSecret(name, value)
}

// keptBecause is why a value keeps its $.
func keptBecause(d newDraft, im *envImport, name string) string {
	_, typed := d.typed[name]
	if plugins.LooksSecret(name) || !typed && mayHoldSecret(d, im, name) {
		return "it may be part of the password."
	}
	if !typed {
		for _, m := range reference.FindAllStringSubmatch(d.dotenv[name], -1) {
			used := m[1] + m[2]
			_, inFile := d.dotenv[used]
			_, byHand := d.typed[used]
			if !inFile && !byHand && (m[1] != "" || envName.MatchString(used)) && !slices.Contains([]string{"HOME", "USER", "LOGNAME", "PATH"}, used) {
				return "nothing here sets " + used + "."
			}
		}
	}
	return "a switch sets that text, not what it stands for."
}

// keptAsWritten are the names, of a new context, whose value has a $... that no switch fills in.
func keptAsWritten(d newDraft, im *envImport) []string {
	text := map[string]string{}
	for name, value := range d.dotenv {
		if !d.quoted[name] && !slices.Contains(im.done, name) {
			text[name] = value
		}
	}
	for name, v := range d.typed {
		delete(text, name)
		if !v.quoted {
			text[name] = v.value
		}
	}
	delete(text, "PATH")
	var names []string
	for name, value := range text {
		if slices.ContainsFunc(reference.FindAllStringSubmatch(value, -1), func(m []string) bool {
			_, inFile := d.dotenv[m[2]]
			_, typed := d.typed[m[2]]
			return m[1] != "" || inFile || typed || envName.MatchString(m[2])
		}) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func readNewDotenv(dir string) (map[string]string, map[string]bool, error) {
	path := filepath.Join(dir, ".env")
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil, nil
	case err != nil:
		return nil, nil, err
	case !info.Mode().IsRegular():
		return nil, nil, errors.New("it is not a regular file")
	}
	return readDotenvLines(path)
}

func (a *app) prepareNew(cfg *config.Config, d newDraft) (*envImport, error) {
	cfg.SetContextKey(d.name, "folder", d.folder)
	if d.email != "" {
		cfg.Set(d.name, "git.email", asText(d.email))
	}
	draftApp := *a
	draftApp.cfg = cfg
	file := maps.Clone(d.dotenv)
	delete(file, "PATH")
	im := &envImport{a: &draftApp, context: d.name, file: file, quoted: d.quoted, draft: true}
	saved := config.Settings{}
	// PATH is not text like the others: its $PATH is the terminal's own, which coswitch fills in.
	path, quoted := d.dotenv["PATH"], d.quoted["PATH"]
	if v, typed := d.typed["PATH"]; typed {
		path, quoted = v.value, v.quoted
	}
	if pathLeftOut(path, quoted) == "" {
		form, _ := ownPath(path, quoted)
		saved["env.PATH"] = form
		cfg.Set(d.name, "env.PATH", form)
	}
	for _, name := range sortedKeys(d.typed) {
		v := d.typed[name]
		if name == "PATH" {
			continue
		}
		if v.secret {
			item := im.stageNewSecret(name, v.value)
			saved["secrets."+name] = item
			cfg.Set(d.name, "secrets."+name, item)
		} else {
			saved["env."+name] = asText(v.value)
			cfg.Set(d.name, "env."+name, saved["env."+name])
		}
	}
	braceLines(file, d)
	im.lines = im.fillsItself(saved)
	for name := range file {
		if im.lines[name] == nil {
			file[name] = d.dotenv[name]
		}
	}
	for _, name := range sortedKeys(file) {
		if _, typed := d.typed[name]; !typed {
			if err := im.take(name, file[name], saved); err != nil {
				return nil, err
			}
		}
	}
	data, err := cfg.Bytes()
	if err != nil {
		return nil, err
	}
	im.a.cfg, err = config.Parse(cfg.Path, data)
	if err != nil {
		return nil, err
	}
	return im, nil
}

// braceLines writes ${X} for a $X in a line of .env that names another line, a typed variable, the home
// folder or the user, which is what .env means by it. A name that may be a password keeps its $.
func braceLines(file map[string]string, d newDraft) {
	for name, value := range file {
		if d.quoted[name] || plugins.LooksSecret(name) {
			continue
		}
		file[name] = wholeReference.ReplaceAllStringFunc(value, func(ref string) string {
			used := wholeReference.FindStringSubmatch(ref)[2] // empty for one already in braces
			_, inFile := d.dotenv[used]
			_, typed := d.typed[used]
			if used != "" && used != name && used != "PATH" && (inFile || typed || slices.Contains([]string{"HOME", "USER", "LOGNAME"}, used)) {
				return "${" + used + "}"
			}
			return ref
		})
	}
}

func (im *envImport) stageNewSecret(name, value string) string {
	item := im.context + "/" + name + "/" + rand.Text()
	im.values = append(im.values, itemValue{name, item, value})
	return item
}

func (im *envImport) saveNew(revision string) (err error) {
	changed := errors.New("the contexts file changed while saving; run coswitch new again")
	if im.a.holdRevision() != revision {
		return changed
	}
	if len(im.values) > 0 {
		if _, err := im.open(); err != nil {
			return fmt.Errorf("nothing was saved: %w", err)
		}
	}
	// Killed here, the values would stay in the keychain with no context that names them. So a ctrl-c or a
	// closed window stops the save, and what went in comes out.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(stop)
	stopped := errors.New("stopped; nothing was saved")
	var stored []string
	defer func() {
		if err == nil {
			return
		}
		if len(stop) > 0 {
			err = stopped // whatever else it broke on the way
		}
		for _, item := range stored {
			if cleanup := im.store.Delete(item); cleanup != nil && !errors.Is(cleanup, secret.ErrNotFound) {
				err = errors.Join(err, fmt.Errorf("remove the unsaved keychain item with %s", im.store.DeleteCommand(item)))
			}
		}
	}()
	for _, v := range im.values {
		stored = append(stored, v.item)
		if err := im.store.Set(v.item, v.value); err != nil {
			return fmt.Errorf("could not keep %s in the keychain; check that it is available and unlocked, then run coswitch new again", v.name)
		}
	}
	if im.a.holdRevision() != revision {
		return changed
	}
	if len(stop) > 0 {
		return stopped
	}
	if err := im.a.cfg.Save(); err != nil {
		return fmt.Errorf("save %s in %s: %w", im.context, im.a.short(im.a.cfg.Path), err)
	}
	return nil
}
