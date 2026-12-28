package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/hold"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
)

type heldLine struct {
	key     string
	message hold.Message
	// unchecked stands instead of a question: nothing could look at the line. commit says whether what
	// went unchecked is a commit.
	unchecked bool
	commit    bool
}

// holdGitTime is all git gets for one line: cold, it takes far less, and nobody waits longer without
// wondering. What needs no git has the rest of the answer's time.
const holdGitTime = 1400 * time.Millisecond

func (a *app) judgeHold(ctx context.Context, where, on, line string, zsh, commitsOnly bool, aliases map[string]string, quiet []string) *heldLine {
	if a.load() != nil {
		// Without the contexts nothing can be told, so a line that would have been looked at is said.
		for _, command := range (&hold.Judge{Aliases: aliases}).Line(line) {
			if _, verb, _ := hold.Git(command.Words); !commitsOnly || command.Commit && verb != "tag" {
				return &heldLine{unchecked: true, commit: command.Commit}
			}
		}
		return nil
	}
	directory := func(dirs []string) string {
		dir := where
		for _, next := range dirs {
			if dir = hold.Directory(dir, next, a.home); dir == "" {
				break
			}
		}
		return dir
	}
	asking, cancel := context.WithTimeout(ctx, holdGitTime)
	defer cancel()
	// Folders where git was too slow to say what a word stands for.
	var unread []string
	judge := hold.Judge{
		Aliases: aliases,
		GitAlias: func(dirs []string, name string) string {
			dir := directory(dirs)
			if dir == "" || !zsh && len(dirs) != 0 {
				return ""
			}
			out, err := holdGit(asking, dir, nil, nil, "config", "--get", "alias."+name)
			if err != nil {
				if asking.Err() != nil {
					unread = append(unread, dir)
				}
				return ""
			}
			return out
		},
	}
	commands := judge.Line(line)
	if len(commands) == 0 && len(unread) == 0 {
		return nil
	}
	places := a.holdPlaces()
	onProduction := a.state.Guarded
	if c, _, err := a.cfg.Resolve(on); err == nil {
		onProduction = onProduction || c.Confirm
	}

	// Address and other settings each get their own answer. A whole zsh line shows the address first.
	var unchecked, commits bool
	kinds := []bool{true, false}
	if commitsOnly {
		kinds = kinds[:1]
	}
	for _, commit := range kinds {
		for _, command := range commands {
			// A commit is looked at however late it is, so that it can be said that nothing did.
			if command.Commit != commit || !zsh && len(command.Dirs) != 0 {
				continue
			}
			// An annotated tag carries an address and is no commit.
			if _, verb, _ := hold.Git(command.Words); commitsOnly && verb == "tag" {
				continue
			}
			dir := directory(command.Dirs)
			if dir == "" {
				continue
			}
			folder, names := hold.At(places, dir)
			// Commits alone are held in a context's folder and nowhere else: nothing is guessed from history.
			if slices.Contains(names, on) || folder == "" && (commitsOnly || !zsh || !holdHistoryCommit(command)) {
				continue
			}
			if folder == "" {
				folder = dir
			}
			kind := "settings"
			if commit {
				kind = "address"
			}
			key := base64.RawStdEncoding.EncodeToString([]byte(kind + "\x00" + folder + "\x00" + on))
			if slices.Contains(quiet, key) {
				continue
			}
			message := hold.Message{On: on, OnProduction: onProduction}
			if commit {
				late := a.holdCommit(asking, &message, command, names, dir)
				unchecked, commits = unchecked || late, commits || late
			} else if ctx.Err() != nil {
				unchecked = true
				continue
			} else {
				a.holdSettings(&message, command, names, dir, line)
			}
			if len(message.Rows)+len(message.Cannot) > 0 {
				return &heldLine{key: key, message: message, commit: commit}
			}
		}
	}
	// An alias nobody could open may stand for a commit.
	for _, dir := range unread {
		if folder, names := hold.At(places, dir); folder != "" && !slices.Contains(names, on) {
			unchecked, commits = true, true
		}
	}
	if unchecked {
		return &heldLine{unchecked: true, commit: commits}
	}
	return nil
}

func (a *app) orderHoldNames(names []string) []string {
	last := a.recentContexts()
	rank := func(name string) (bool, int) {
		c, _, _ := a.cfg.Resolve(name)
		live := c != nil && c.Confirm
		i := slices.Index(last, name)
		if i < 0 {
			i = len(last)
		}
		return live, i
	}
	slices.SortStableFunc(names, func(x, y string) int {
		liveX, i := rank(x)
		liveY, j := rank(y)
		if liveX != liveY {
			if liveX {
				return 1
			}
			return -1
		}
		return cmp.Compare(i, j)
	})
	return names
}

type holdPlan struct {
	*plan
	changes []terminal.Change
}

// planHold works out a switch without doing any of it: Enter must not run a person's plugin or open
// the keychain, either of which may ask for something. What those give is compared as written.
func (a *app) planHold(name string) (holdPlan, error) {
	p, err := a.planQuiet(terminal.Frame{Context: name})
	if err != nil {
		return holdPlan{}, err
	}
	changes := a.state.Copy().Apply(p.vars(), p.dirs(), a.lookup)
	return holdPlan{p, changes}, nil
}

// holdCannot is what the question says of a context that switching to would fail: its name and the
// first line of the error `use` would give.
func holdCannot(name string, err error) hold.Cannot {
	why, _, _ := strings.Cut(strings.TrimPrefix(err.Error(), name+": "), "\n")
	return hold.Cannot{Name: name, Why: plugins.HideInText(why), Use: "coswitch use " + shellWord(name)}
}

// holdDiffers says whether a context has a setting the terminal lacks, as written. It is all there is to
// go by for one that cannot be planned. Who commits is judged by the address, not here.
func (a *app) holdDiffers(name string) bool {
	_, raw, err := a.cfg.Resolve(name)
	if err != nil {
		return false
	}
	cur := a.rawSettings(a.state.Frame)
	for key, value := range raw {
		if key != "git.email" && key != "git.name" && key != "git.signing_key" && cur[key] != value {
			return true
		}
	}
	return false
}

// holdEmail is the address a context names for commits, as far as it can be read without planning a
// switch: "" when it names none, or one that is secret or cannot be filled in.
func (a *app) holdEmail(name string) string {
	c, raw, err := a.cfg.Resolve(name)
	if err != nil || raw["git.email"] == "" || a.sensitive(raw, "git.email") {
		return ""
	}
	in, err := a.resolveSettings(terminal.Frame{Context: c.Name}, raw, a.state.BaseLookup(a.lookup), true)
	if err != nil {
		return ""
	}
	return in.Settings["git.email"]
}

// holdMostCannot is how many broken contexts of one folder the question explains.
const holdMostCannot = 3

type holdSetting struct {
	name, variable, now string
	values              map[string]string
	masked              bool
	unset               bool
}

func (a *app) holdSettings(m *hold.Message, command hold.Command, names []string, dir, line string) {
	names = a.orderHoldNames(names)
	settings := map[string]*holdSetting{}
	var order []string
	var rows []hold.Row
	var cannot []hold.Cannot // on the message only at the end: a later context can still settle the line
	for _, name := range names {
		p, err := a.planHold(name)
		if err != nil {
			if a.holdDiffers(name) && len(cannot) < holdMostCannot {
				cannot = append(cannot, holdCannot(name, err))
			}
			continue
		}
		changes := a.holdSettingChanges(p, command)
		if len(changes) == 0 {
			// This folder already has an option that would use the settings in the terminal.
			return
		}
		if len(rows) == 9 {
			continue
		}
		rows = append(rows, hold.Row{Name: name, Production: p.context.Confirm})
		for _, c := range changes {
			s := settings[c.name]
			if s == nil {
				s = &holdSetting{name: c.name, variable: c.variable, now: c.now, values: map[string]string{}, masked: c.masked, unset: c.unset}
				order = append(order, c.name)
				settings[c.name] = s
			}
			s.values[name] = c.values[name]
			s.masked = s.masked || c.masked
			if s.masked && c.masked {
				s.now = c.now
			}
		}
	}
	if len(order) == 0 {
		if len(cannot) > 0 {
			m.Names, m.Cannot = names, cannot
		}
		return
	}
	tool := filepath.Base(command.Words[0])
	plugin := a.reg.Plugin(tool)
	mentioned := holdMentions(line, command.Words[1:], dir)
	rank := func(s *holdSetting) int {
		var n int
		if s.masked {
			n += 8
		}
		if s.name != tool && plugin != s.name {
			n += 4
		}
		if !mentioned[s.variable] {
			n += 2
		}
		if s.unset {
			n++
		}
		return n
	}
	slices.SortStableFunc(order, func(x, y string) int { return cmp.Compare(rank(settings[x]), rank(settings[y])) })
	shown := settings[order[0]]
	for i := range rows {
		if value, ok := shown.values[rows[i].Name]; ok {
			rows[i].Value = value
		} else {
			rows[i].Value = shown.now
		}
	}
	m.Names, m.Rows, m.Cannot = names, rows, cannot
	m.Title, m.Now, m.Also = shown.name+" would be:", shown.now, order[1:]
}

// holdSettingChanges is what switching would change for a line that makes no commit, each by the name a
// person gave it.
func (a *app) holdSettingChanges(p holdPlan, command hold.Command) []holdSetting {
	a.next = &p.frame
	defer func() { a.next = nil }()
	var changes []holdSetting
	seen := map[string]int{}
	cur := a.rawSettings(a.state.Frame)
	drift := a.state.Drift(a.lookup)
	add := func(name, variable, now, next string, unset bool) {
		s := holdSetting{name, variable, now, map[string]string{p.context.Name: next}, now == mask || next == mask, unset}
		if i, ok := seen[name]; ok {
			changes[i] = s
			return
		}
		seen[name], changes = len(changes), append(changes, s)
	}
	typed := func(variable string) bool {
		return slices.ContainsFunc(command.Env, func(s string) bool { return strings.HasPrefix(s, variable+"=") })
	}
	// has says whether the terminal still has what coswitch gave a variable.
	has := func(variable string) bool {
		_, ok := a.lookup(variable)
		return ok && !slices.Contains(drift, variable)
	}

	for _, c := range p.changes {
		from := c.From
		if from == "" {
			from = a.state.By[c.Name]
		}
		plugin, _, _ := strings.Cut(from, ".")
		switch {
		case c.Internal, typed(c.Name), c.Name == "PATH" && c.From == "":
			continue // PATH says nothing to anybody: the version put on it is compared below
		case plugin == "kubernetes":
			continue // the file changes and not the variable: compared below
		case from == "git.email", from == "git.name", from == "git.signing_key",
			c.Name == "GIT_AUTHOR_EMAIL", c.Name == "GIT_COMMITTER_EMAIL":
			continue // only a commit carries these, and a commit is judged by its address
		case c.From == "" && a.holdAsWritten(from, cur):
			continue // the quiet plan did not run what sets it, which is not the same as not setting it
		}
		if key := "env." + c.Name; c.From == key && keychainDerived(p.raw, key, a.reg) && cur[key] == p.raw[key] && has(c.Name) {
			continue // the same keychain item, not read
		}
		name := c.Name
		lane := terminal.LaneOfSetting(from)
		if lane != "" && lane != terminal.Variables {
			name = lane
		}
		if _, ok := seen[name]; ok && (lane == "" || c.From != a.leading(lane)) {
			continue
		}
		shown := func(value *string, before bool) string {
			if value == nil {
				return "not set"
			}
			if *value == "" {
				return "empty"
			}
			return a.said(c.Name, *shownPath(value, c.Hidden), c.Secret || before && a.state.HoldsSecret(c.Name))
		}
		now, next := shown(c.Old, true), shown(c.New, false)
		if from == "git.ssh_key" { // the key is what a person named, not the command made of it
			name, now, next = a.reg.Label(from), "not set", "not set"
			if cur[from] != "" {
				now = a.shown(cur, from)
			}
			if p.raw[from] != "" {
				next = p.shown(from)
			}
		}
		add(name, c.Name, now, next, c.Old == nil)
	}

	keys := sortedKeys(cur)
	keys = append(keys, sortedKeys(p.raw)...)
	slices.Sort(keys)
	for _, key := range slices.Compact(keys) {
		plugin, name, _ := strings.Cut(key, ".")
		switch {
		case plugin == "secrets":
			if _, ok := p.raw["env."+name]; ok || typed(name) || cur[key] == p.raw[key] && has(name) {
				continue
			}
			now, next := "not set", "not set"
			if _, ok := a.lookup(name); ok {
				now = mask
			}
			if _, ok := a.state.BaseLookup(a.lookup)(name); ok || p.raw[key] != "" {
				next = mask
			}
			if now != next || p.raw[key] != "" {
				add(name, name, now, next, now == "not set")
			}
		case a.holdAsWritten(key, cur):
			drifted := slices.ContainsFunc(drift, func(v string) bool { return terminal.LaneOfSetting(a.state.By[v]) == terminal.LaneOfSetting(key) })
			if _, ok := seen[plugin]; ok || cur[key] == p.raw[key] && !drifted {
				continue
			}
			now, next := "not set", "not set"
			if cur[key] != "" {
				now = a.shown(cur, key)
			}
			if p.raw[key] != "" {
				next = p.shown(key)
			}
			add(plugin, plugin, now, next, cur[key] == "")
		}
	}

	a.holdVersions(p, cur, add)
	a.holdCluster(p, cur, add)
	return changes
}

// holdAsWritten says whether a setting is one a quiet plan does not work out, a secret or what a plugin
// of the person's makes of it, so that only what is written can be compared.
func (a *app) holdAsWritten(key string, cur config.Settings) bool {
	plugin, _, _ := strings.Cut(key, ".")
	_, theirs := a.reg.Get(plugin).(*plugins.External)
	return theirs || plugin == "secrets" && cur[key] != ""
}

// holdVersions compares the language version PATH leads to with the one the switch would put first.
func (a *app) holdVersions(p holdPlan, cur config.Settings, add func(name, variable, now, next string, unset bool)) {
	path, _ := a.lookup("PATH")
	base, _ := a.state.BaseLookup(a.lookup)("PATH")
	for _, key := range (plugins.Versions{}).Keys() {
		lang := key.Name
		if cur["versions."+lang] == "" && p.settings["versions."+lang] == "" {
			continue
		}
		all := plugins.Installed(lang, a.home)
		first := func(path string) *plugins.Install {
			for _, dir := range filepath.SplitList(path) {
				for i := range all {
					if slices.Contains(all[i].Bins, dir) {
						return &all[i]
					}
				}
			}
			return nil
		}
		version := func(i *plugins.Install) string {
			if i == nil {
				return "the system's"
			}
			return i.Version
		}
		next := first(base)
		if want := p.settings["versions."+lang]; want != "" {
			next = plugins.Match(all, want)
		}
		if now := first(path); version(now) != version(next) {
			add(lang, lang, version(now), version(next), now == nil)
		}
	}
}

// holdCluster compares the cluster kubectl uses now with the one it would. Switching rewrites the file
// KUBECONFIG names, so the variable itself says nothing.
func (a *app) holdCluster(p holdPlan, cur config.Settings, add func(name, variable, now, next string, unset bool)) {
	if !hasSection(cur, "kubernetes") && !hasSection(p.raw, "kubernetes") {
		return
	}
	said := func(context, namespace string) string {
		if context == "" {
			return "not set"
		}
		return plugins.HideInText(context) + ", namespace " + plugins.HideInText(cmp.Or(namespace, "default"))
	}
	context, namespace, ok := a.kubeNow()
	now := said(context, namespace)
	if !ok {
		now = "not set"
	}
	context, namespace, ok = a.laneKube(p.plan)
	if next := said(context, namespace); ok && now != next {
		add("kubectl", "KUBECONFIG", now, next, now == "not set")
	}
}

func holdMentions(line string, args []string, dir string) map[string]bool {
	mentioned := map[string]bool{}
	add := func(s string) {
		for _, word := range strings.FieldsFunc(s, func(r rune) bool {
			return r != '_' && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && (r < 'a' || r > 'z')
		}) {
			mentioned[word] = true
		}
	}
	add(line)
	seen := map[string]bool{}
	const limit = 64 << 10
	for _, arg := range args {
		name := arg
		if !filepath.IsAbs(name) {
			name = dir + "/" + name
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		info, err := os.Stat(name)
		if err != nil || !info.Mode().IsRegular() || info.Size() >= limit {
			continue
		}
		f, err := os.Open(name)
		if err != nil {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(f, limit))
		// Reading this file is optional evidence for what to show.
		_ = f.Close()
		if err == nil && len(data) < limit && bytes.IndexByte(data, 0) < 0 && utf8.Valid(data) {
			add(string(data))
		}
	}
	return mentioned
}
