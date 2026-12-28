package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/hold"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// folderMove is the terminal going into another folder; of names the context whose folder it is.
type folderMove struct{ to, was, of string }

func (a *app) folderPath(dir string) string {
	if rest, ok := strings.CutPrefix(dir, "~/"); ok {
		return filepath.Join(a.home, rest)
	}
	if dir == "~" {
		return a.home
	}
	return dir
}

// folderMove is where the context's folder takes this terminal, nil when it has none or the terminal
// is in it already.
func (a *app) folderMove(p *plan) (*folderMove, error) {
	if p.context == nil || p.context.Folder == "" {
		return nil, nil
	}
	dir := a.folderPath(p.context.Folder)
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("%s: folder %s must be an absolute path or start with ~/\n`coswitch edit %s` changes it", p.context.Name, p.context.Folder, shellWord(p.context.Name))
	}
	to, err := os.Stat(dir)
	if err != nil || !to.IsDir() {
		return nil, fmt.Errorf("%s: folder %s is not a directory\ncreate it, or change it with `coswitch edit %s`", p.context.Name, p.context.Folder, shellWord(p.context.Name))
	}
	was, err := os.Getwd()
	if err != nil {
		return &folderMove{to: dir, of: p.frame.Context}, nil
	}
	if within(was, dir) {
		return nil, nil
	}
	return &folderMove{to: dir, was: was, of: p.frame.Context}, nil
}

// folderBack is what undoing move does to this terminal's folder: where it takes it, or the line
// saying where it stays, with why when that line says why it could not go. ctx is the context the
// terminal is left with, nil without one. An expiry moves nobody, since nobody asked at that moment.
func (a *app) folderBack(move *terminal.Move, ctx *config.Context, expired bool) (to *folderMove, stays string, why bool) {
	var want string // the folder of the context
	if ctx != nil && ctx.Folder != "" {
		want = a.folderPath(ctx.Folder)
	}
	if move == nil && want == "" {
		return nil, "", false
	}
	was, err := os.Getwd()
	if err != nil {
		return nil, "folder unchanged: the current one cannot be read", true
	}
	stays = "folder stays " + a.short(was)
	if move != nil && !expired && within(was, move.To) {
		// Switches away and back can end a move where it began: then there is nowhere to go.
		if sameDir(was, move.From) || sameDir(move.From, move.To) {
			return nil, "", false
		}
		if no := unenterable(move.From); no != "" {
			return nil, stays + ", " + a.short(move.From) + " " + no, true
		}
		return &folderMove{to: move.From, was: was}, "", false
	}
	switch {
	case want != "":
		if !within(was, want) {
			return nil, stays + ", not " + ctx.Name + "'s " + a.short(want), false
		}
	case expired:
		if within(was, move.To) {
			return nil, stays, false
		}
	case !sameDir(was, move.From):
		return nil, stays + ", not back to " + a.short(move.From), false
	}
	return nil, "", false
}

// moved keeps where this terminal was before coswitch first moved it, for `off`, as the state does
// with each variable. It is kept when the terminal gets back there, since `back` can move it again,
// but the next switch starts afresh: from there, or from a folder below it that the person walked to.
// So does a move from anywhere else they went by hand: a switch from there, an undo from where it
// leads.
func (a *app) moved(was, to string, undo bool) {
	from := was
	if undo {
		from = to
	}
	if old := a.state.Folder; old != nil && within(was, old.To) && (undo || !sameDir(old.From, old.To)) {
		from = old.From
	}
	a.state.Folder = &terminal.Move{From: from, To: to}
}

// unenterable says why a directory cannot be gone back to, "" when it can.
func unenterable(dir string) string {
	// Its dot entry is found only in a directory that can also be entered.
	_, err := os.Stat(dir + string(filepath.Separator) + ".")
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "no longer exists"
	case err != nil:
		return "cannot be entered"
	}
	return ""
}

func sameDir(x, y string) bool {
	a, err1 := os.Stat(x)
	b, err2 := os.Stat(y)
	return err1 == nil && err2 == nil && os.SameFile(a, b)
}

// within says whether dir is folder or lies under it, following symlinks (macOS's /var is
// /private/var).
func within(dir, folder string) bool {
	d, err1 := filepath.EvalSymlinks(dir)
	f, err2 := filepath.EvalSymlinks(folder)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(f, d)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (a *app) folderCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "folder [CONTEXT [DIR]]",
		Short: "Give a saved context its folder",
		Long: `Save a folder for a context so use goes there and hold knows which work belongs
there. With no arguments, give the context of this terminal the current folder.
With just a name, give that context the current folder.`,
		Example: "  coswitch folder    # give the current context this folder",
		Args:    cobra.MaximumNArgs(2),
		RunE:    func(_ *cobra.Command, args []string) error { return a.saveFolder(args) },
	}
}

func (a *app) saveFolder(args []string) error {
	if err := a.load(); err != nil {
		return err
	}
	if len(args) == 0 && len(a.cfg.Order) == 0 {
		return fmt.Errorf("there are no contexts yet; %s", a.firstContextHint())
	}
	name := a.state.Context
	if len(args) > 0 {
		var err error
		name, err = a.findContext(args[0])
		if err != nil {
			return err
		}
	}
	if name == "" || a.cfg.Contexts[name] == nil {
		return errors.New("name a saved context with `coswitch folder CONTEXT`")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("read the current folder: %w", err)
	}
	folder := cwd
	if len(args) == 2 {
		folder = args[1]
	}
	dir := hold.Directory(cwd, folder, a.home)
	if dir == "" || !holdField(dir) {
		return fmt.Errorf("%s is not a folder that can be used; give a folder that exists", a.short(folder))
	}
	// A new terminal starts at home: hold would take every repository under it for this context's.
	if len(args) < 2 && sameDir(dir, a.home) {
		return fmt.Errorf("this is your home folder; go to the folder %s works in, or give it: coswitch folder %s DIR", name, shellWord(name))
	}
	ctx, _, err := a.cfg.Resolve(name)
	if err != nil {
		return err
	}
	if ctx.Folder != "" && sameDir(a.folderPath(ctx.Folder), dir) {
		a.say("The folder for " + name + " is already " + a.short(dir))
		return nil
	}
	was := ""
	if ctx.Folder != "" {
		was = " (was " + ctx.Folder + ")"
	}
	a.cfg.SetContextKey(name, "folder", a.short(dir))
	if err := a.cfg.Save(); err != nil {
		return fmt.Errorf("save the folder for %s: %w", name, err)
	}
	a.say("Saved " + a.short(dir) + " as the folder for " + name + " in " + a.short(a.cfg.Path) + was)
	return nil
}
