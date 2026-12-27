// Package config reads and edits coswitch's config file: named contexts, each a map of plugins, each
// plugin a map of its keys.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/loosilo/contextswitch/internal/safefile"
)

// Settings maps a setting's full name ("kubernetes.namespace") to its value.
type Settings map[string]string

// Context is one named context, as written: without what it extends.
type Context struct {
	Name        string
	Description string
	Extends     string
	Folder      string // the directory `coswitch use` moves the terminal into
	Confirm     bool
	Expires     time.Duration
	// Cleared lists settings and context keys explicitly cleared with null, overriding inheritance.
	// "git." is all of git.
	Cleared  []string
	Settings Settings
	Line     int
	Lines    map[string]int // the line of each setting
	Written  []string       // the settings in the order of the file; Resolve puts what it extends first
}

// Config holds the parsed context index and the YAML document used for edits.
// Set, Unset, SetContextKey and Clear edit the document. Resolve sees those edits after the
// document is parsed again or saved and reloaded. RemoveContext also updates the parsed index.
type Config struct {
	Path     string
	Exists   bool
	Contexts map[string]*Context
	Order    []string
	Notes    []NameNote // where a spelling shared with a user's plugin kept its old meaning
	Regions  []string   // discover.regions
	Sessions []string   // discover.sessions
	// discover.offered: each account discover has shown, and its roles then. nil roles are an
	// account an earlier discover recorded without roles: its roles are unknown and imported.
	Offered map[string][]string
	doc     *yaml.Node
}

// Short is the setting a name stands for when a context gives it one value rather than a map: with
// `docker: colima`, docker.context. The cli package sets it, since only the plugins know. "" is none.
var Short = func(name string) string { return "" }

// Unknown says why a name that is given one value is no setting, "" when there is a plugin of that name.
// The cli package sets it too.
var Unknown = func(name string) string { return "" }

// Section is the plugin a map or a whole-section null belongs to. Nil keys means null.
var Section = func(name string, keys, cleared []string) string { return name }

// UserSource is the file for a name supplied by the user. The cli package sets it too.
var UserSource = func(name string) string { return "" }

// Replaced is told of each plain value that takes a secret's place, which is then hidden as the secret
// was. The cli package sets it too.
var Replaced = func(key, value string) {}

// Context keys that are not plugins.
var contextKeys = map[string]bool{"description": true, "extends": true, "folder": true, "confirm": true, "expires": true}

// ReservedContextKey reports the context keys that were already reserved in 0.1.0.
func ReservedContextKey(name string) bool {
	switch name {
	case "description", "extends", "folder", "confirm", "expires":
		return true
	}
	return false
}

// ContextKeys lists the settings of a context itself.
func ContextKeys() []string { return slices.Sorted(maps.Keys(contextKeys)) }

func contextKey(name string) bool {
	return contextKeys[name] && (ReservedContextKey(name) || UserSource(name) == "")
}

func sectionPlugin(name string, v *yaml.Node) string {
	if v.Kind != yaml.MappingNode {
		return Section(name, nil, nil)
	}
	keys := make([]string, 0, len(v.Content)/2)
	var cleared []string
	for i := 0; i < len(v.Content); i += 2 {
		k, val := v.Content[i], v.Content[i+1]
		if val.Tag == "!!null" {
			cleared = append(cleared, k.Value)
		} else {
			keys = append(keys, k.Value)
		}
	}
	return Section(name, keys, cleared)
}

// DefaultPath is $COSWITCH_CONFIG, or the config.yaml selected during init.
func DefaultPath(home string) string {
	if p := os.Getenv("COSWITCH_CONFIG"); p != "" {
		return p
	}
	return SelectedPath(home)
}

// SelectedPath is the config.yaml selected during init, regardless of COSWITCH_CONFIG.
func SelectedPath(home string) string {
	path := filepath.Join(Dir(home), "config.yaml")
	if target, err := os.Readlink(path); err == nil {
		if filepath.IsAbs(target) {
			return target
		}
		return filepath.Join(filepath.Dir(path), target)
	}
	return path
}

// Dir is coswitch's config directory, which also holds plugins/ and eks.kubeconfig.
func Dir(home string) string {
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "coswitch")
	}
	return filepath.Join(home, ".config", "coswitch")
}

// Load reads the file at path. A missing file is a config with no contexts.
func Load(path string) (*Config, error) {
	c := &Config{Path: path, Contexts: map[string]*Context{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	c.Exists = true
	return c, c.parse(b)
}

// Parse reads a config from bytes, for checking an edit before it is saved.
func Parse(path string, b []byte) (*Config, error) {
	c := &Config{Path: path, Exists: true, Contexts: map[string]*Context{}}
	return c, c.parse(b)
}

func (c *Config) errorf(n *yaml.Node, format string, a ...any) error {
	return fmt.Errorf("%s:%d: %s", c.Path, n.Line, fmt.Sprintf(format, a...))
}

// syntaxError is the YAML library's error without anything it quotes from the file. It quotes one
// thing while reading the text: the name after a *, which is a password when one starts with * and
// has no quotes.
func (c *Config) syntaxError(b []byte, err error) error {
	message := strings.TrimPrefix(err.Error(), "yaml: ")
	name, ok := strings.CutPrefix(message, "unknown anchor '")
	if !ok {
		return fmt.Errorf("%s: %s", c.Path, message)
	}
	name = strings.TrimSuffix(name, "' referenced")
	// The library gives no line: it is the first * with that name that is not inside quotes or a word.
	at := regexp.MustCompile(`(?m)(^|[\s\[{,])\*` + regexp.QuoteMeta(name) + `($|[\s\]},])`).FindIndex(b)
	where := c.Path
	if at != nil {
		star := at[0] + bytes.IndexByte(b[at[0]:], '*')
		where += ":" + strconv.Itoa(1+bytes.Count(b[:star], []byte("\n")))
	}
	return fmt.Errorf("%s: a value that starts with `*` needs quotes, as in '*…'; without them YAML reads it as a reference to nothing", where)
}

func (c *Config) parse(b []byte) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return c.syntaxError(b, err)
	}
	c.doc = &doc
	if len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return c.errorf(root, "the file must be a map with a `contexts:` key")
	}
	for i := 0; i < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		switch k.Value {
		case "contexts":
			if v.Tag == "!!null" {
				continue
			}
			if v.Kind != yaml.MappingNode {
				return c.errorf(v, "contexts must be a map of names to contexts")
			}
			for j := 0; j < len(v.Content); j += 2 {
				ctx, err := c.parseContext(v.Content[j], v.Content[j+1])
				if err != nil {
					return err
				}
				c.Contexts[ctx.Name] = ctx
				c.Order = append(c.Order, ctx.Name)
			}
		case "discover":
			var d struct {
				Regions, Sessions []string
				Offered           yaml.Node
			}
			if err := v.Decode(&d); err != nil {
				return c.errorf(v, "discover must look like `discover: {regions: [eu-west-1], sessions: [acme]}`")
			}
			c.Regions, c.Sessions = d.Regions, d.Sessions
			if err := c.parseOffered(&d.Offered); err != nil {
				return err
			}
		default:
			return c.errorf(k, "unknown key %q: the file has `contexts:` and `discover:`", k.Value)
		}
	}
	for _, name := range c.Order {
		if _, _, err := c.Resolve(name); err != nil {
			return err
		}
	}
	return nil
}

func (c *Config) parseContext(k, v *yaml.Node) (*Context, error) {
	ctx := &Context{Name: k.Value, Settings: Settings{}, Line: k.Line, Lines: map[string]int{}}
	if v.Kind == yaml.ScalarNode && v.Tag == "!!null" {
		return ctx, nil
	}
	if v.Kind != yaml.MappingNode {
		return nil, c.errorf(v, "context %s must be a map of plugins, like `kubernetes: {namespace: payments}`", ctx.Name)
	}
	for i := 0; i < len(v.Content); i += 2 {
		pk, pv := v.Content[i], v.Content[i+1]
		if contextKey(pk.Value) {
			if pv.Kind != yaml.ScalarNode {
				return nil, c.errorf(pv, "%s.%s must be a single value", ctx.Name, pk.Value)
			}
			switch pk.Value {
			case "description":
				ctx.Description = pv.Value
			case "extends":
				ctx.Extends = pv.Value
			case "folder":
				if pv.Tag == "!!null" {
					ctx.Cleared = append(ctx.Cleared, "folder")
				} else {
					ctx.Folder = pv.Value
				}
			case "confirm":
				if pv.Value != "true" && pv.Value != "false" {
					return nil, c.errorf(pv, "%s.confirm must be true or false", ctx.Name)
				}
				ctx.Confirm = pv.Value == "true"
			case "expires":
				d, err := time.ParseDuration(pv.Value)
				if err != nil || d <= 0 {
					return nil, c.errorf(pv, "%s.expires must be a duration like 30m or 2h", ctx.Name)
				}
				ctx.Expires = d
			}
			continue
		}
		put := func(full string, k, v *yaml.Node) error {
			if v.Kind != yaml.ScalarNode {
				return c.errorf(v, "%s.%s must be a single value", ctx.Name, full)
			}
			if _, twice := ctx.Lines[full]; twice {
				return c.errorf(k, "%s sets %s twice", ctx.Name, full)
			}
			ctx.Lines[full] = k.Line
			ctx.Written = append(ctx.Written, full)
			if v.Tag == "!!null" {
				ctx.Cleared = append(ctx.Cleared, full)
			} else {
				ctx.Settings[full] = v.Value
			}
			return nil
		}
		plugin := sectionPlugin(pk.Value, pv)
		if pv.Kind == yaml.ScalarNode {
			if pv.Tag == "!!null" && plugin != "" {
				ctx.Cleared = append(ctx.Cleared, plugin+".")
				c.noteSection(ctx, pk, pv, plugin)
				continue
			}
			if full := Short(pk.Value); full != "" {
				if err := put(full, pk, pv); err != nil {
					return nil, err
				}
				c.noteSection(ctx, pk, pv, full)
				continue
			}
		}
		if pv.Kind != yaml.MappingNode {
			if pv.Kind == yaml.ScalarNode && Unknown(pk.Value) != "" {
				return nil, c.errorf(pk, "%s: %s", ctx.Name, Unknown(pk.Value))
			}
			return nil, c.errorf(pv, "%s.%s must be a map of keys, like `%s: {key: value}` (`coswitch set` lists them)", ctx.Name, pk.Value, pk.Value)
		}
		if plugin == "" {
			plugin = pk.Value
		}
		c.noteSection(ctx, pk, pv, plugin)
		for j := 0; j < len(pv.Content); j += 2 {
			kk, kv := pv.Content[j], pv.Content[j+1]
			if err := put(plugin+"."+kk.Value, kk, kv); err != nil {
				return nil, err
			}
		}
	}
	return ctx, nil
}

func (c *Config) noteSection(ctx *Context, k, v *yaml.Node, chosen string) {
	plugin, _, _ := strings.Cut(chosen, ".")
	if from := UserSource(k.Value); from != "" && plugin != k.Value {
		note := NameNote{Context: ctx.Name, Text: fmt.Sprintf("%s:%d: %s uses %s for %s. Your plugin is %s",
			c.Path, k.Line, ctx.Name, chosen, k.Value, from),
			Hint: fmt.Sprintf("Write `%s.KEY` using one of your plugin's keys to select its setting.", k.Value)}
		for i := 0; v.Kind == yaml.MappingNode && i < len(v.Content); i += 2 {
			if v.Content[i+1].Tag == "!!null" {
				continue
			}
			key := v.Content[i].Value
			note.Hint = fmt.Sprintf("If your plugin defines %s, write `%s.%s` for that setting.", key, k.Value, key)
			break
		}
		c.Notes = append(c.Notes, note)
	}
}

// NameNote describes one spelling that retained its built-in meaning.
type NameNote struct {
	Context string
	Text    string
	Hint    string
}

// Resolve returns a context merged with what it extends, and its settings.
func (c *Config) Resolve(name string) (*Context, Settings, error) {
	if name == "" {
		return nil, nil, fmt.Errorf("no context named: a terminal with no context has none to look up")
	}
	var chain []*Context
	seen := map[string]bool{}
	for n := name; n != ""; {
		ctx := c.Contexts[n]
		if ctx == nil {
			if n == name {
				return nil, nil, fmt.Errorf("no context %q in %s", name, c.Path)
			}
			return nil, nil, fmt.Errorf("%s:%d: %s extends %q, which is not a context", c.Path, chain[len(chain)-1].Line, chain[len(chain)-1].Name, n)
		}
		if seen[n] {
			return nil, nil, fmt.Errorf("%s:%d: %s extends itself through %s", c.Path, ctx.Line, name, n)
		}
		seen[n] = true
		chain = append(chain, ctx)
		n = ctx.Extends
	}
	merged := *chain[0]
	merged.Written = nil
	s := Settings{}
	replaced := map[string]bool{} // secrets whose place a nearer plain value took
	for i := len(chain) - 1; i >= 0; i-- {
		for _, k := range chain[i].Written {
			if !slices.Contains(merged.Written, k) {
				merged.Written = append(merged.Written, k)
			}
		}
		for _, k := range chain[i].Cleared {
			maps.DeleteFunc(s, func(full, _ string) bool {
				return full == k || strings.HasSuffix(k, ".") && strings.HasPrefix(full, k)
			})
		}
		// The nearest word wins, whether it is a secret or a plain value. A context that writes both
		// gets the secret.
		for k := range chain[i].Settings {
			if name, ok := strings.CutPrefix(k, "secrets."); ok {
				delete(s, "env."+name)
				delete(replaced, name)
			}
		}
		for k := range chain[i].Settings {
			name, plain := strings.CutPrefix(k, "env.")
			if _, inherited := s["secrets."+name]; !plain || !inherited {
				continue
			}
			if _, both := chain[i].Settings["secrets."+name]; !both {
				delete(s, "secrets."+name)
				replaced[name] = true
			}
		}
		for k, v := range chain[i].Settings {
			s[k] = v
		}
	}
	for name := range replaced {
		if _, ok := s["env."+name]; ok {
			PlainOver(s, name)
		}
	}
	// confirm, expires and folder are inherited: a context extending a guarded one is guarded too.
	for _, ctx := range chain {
		merged.Confirm = merged.Confirm || ctx.Confirm
		if merged.Expires == 0 {
			merged.Expires = ctx.Expires
		}
	}
	for _, ctx := range chain {
		if ctx.Folder != "" || slices.Contains(ctx.Cleared, "folder") {
			merged.Folder = ctx.Folder
			break
		}
	}
	return &merged, s, nil
}

// Set writes one setting into a context, creating the context and the plugin's map when needed.
// The file keeps its comments and order.
func (c *Config) Set(context, full, value string) {
	ctx := mapping(mapping(c.root(), "contexts", true), context, true)
	section, key := c.settingAt(ctx, full)
	setScalar(section, key, value, true)
	plugin, _, _ := strings.Cut(full, ".")
	keepSectionOwner(ctx, section, plugin)
}

// inherited are the names of the settings of a plugin that a context has from the one it extends, as the
// document says it now.
func (c *Config) inherited(ctx *yaml.Node, plugin string) []string {
	var out []string
	for i := 0; i < len(ctx.Content); i += 2 {
		if ctx.Content[i].Value != "extends" {
			continue
		}
		if _, s, err := c.Resolve(ctx.Content[i+1].Value); err == nil {
			for _, key := range slices.Sorted(maps.Keys(s)) {
				if name, ok := strings.CutPrefix(key, plugin+"."); ok {
					out = append(out, name)
				}
			}
		}
	}
	return out
}

func has(section *yaml.Node, key string) bool {
	for i := 0; i < len(section.Content); i += 2 {
		if section.Content[i].Value == key {
			return true
		}
	}
	return false
}

// settingAt is where a setting of a context is written, or is to be: the key of one value, as in
// `docker: colima`, where the file has that, else the key in its plugin's map. A plugin that has one
// value and gets a second setting has it moved into a map with it. One that is null gets a null for each
// setting it leaves out, so that they stay out when one of them is set.
func (c *Config) settingAt(ctx *yaml.Node, full string) (section *yaml.Node, key string) {
	plugin, name, _ := strings.Cut(full, ".")
	var own *yaml.Node
	for i := 0; i < len(ctx.Content); i += 2 {
		k, v := ctx.Content[i], ctx.Content[i+1]
		if contextKey(k.Value) {
			continue
		}
		its := sectionPlugin(k.Value, v) == plugin
		if its && v.Kind == yaml.MappingNode && (own == nil || has(v, name)) { // env and variables can both be there
			own = v
		}
		if v.Kind != yaml.ScalarNode {
			continue
		}
		short := Short(k.Value)
		if its && v.Tag == "!!null" {
			out := slices.DeleteFunc(c.inherited(ctx, plugin), func(n string) bool { return n == name })
			if short != full || len(out) > 0 {
				nulls := yaml.Node{Kind: yaml.MappingNode}
				for _, n := range out {
					nulls.Content = append(nulls.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: n}, null())
				}
				*v = nulls
				return v, name
			}
		}
		if short == full {
			return ctx, k.Value
		}
		if its && short != "" {
			_, first, _ := strings.Cut(short, ".")
			one := *v
			*v = yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Value: first}, &one}}
			return v, name
		}
	}
	if own != nil {
		return own, name
	}
	// Where nothing is written yet, a variable goes in by its name, and the one setting of a tool by the
	// tool's: that is how a person writes them.
	switch full {
	case Short(plugin):
		return ctx, plugin
	case Short(name):
		if !has(ctx, name) && Section(name, nil, nil) == "" && (plugin == "env" || plugin == "versions") {
			return ctx, name
		}
	}
	if UserSource(plugin) != "" && (has(ctx, plugin) || Section(plugin, []string{name}, nil) != plugin) {
		return ctx, full // a one-key map would belong to a different plugin, or replace its setting
	}
	return mapping(ctx, plugin, true), name
}

// Unset removes one setting from a context, and the plugin's map when it is left empty.
func (c *Config) Unset(context, full string) {
	plugin, name, _ := strings.Cut(full, ".")
	ctx := mapping(mapping(c.root(), "contexts", true), context, true)
	for i := 0; i < len(ctx.Content); i += 2 {
		k, v := ctx.Content[i], ctx.Content[i+1]
		switch {
		case contextKey(k.Value):
			continue
		case v.Kind == yaml.MappingNode && sectionPlugin(k.Value, v) == plugin:
			remove(v, name)
			if len(v.Content) > 0 {
				if sectionPlugin(k.Value, v) != plugin {
					qualifySection(ctx, i, plugin)
					return
				}
				continue
			}
		case v.Kind != yaml.ScalarNode || Short(k.Value) != full:
			continue
		}
		remove(ctx, k.Value)
		return
	}
}

// qualifySection keeps a mapping with the user's plugin when an edit leaves only keys
// that would now be read as a built-in setting, e.g. kubectl: {context: shop}.
func qualifySection(ctx *yaml.Node, i int, plugin string) {
	k, v := ctx.Content[i], ctx.Content[i+1]
	items := v.Content
	items[0].HeadComment = strings.TrimSpace(k.HeadComment + "\n" + items[0].HeadComment)
	last := items[len(items)-1]
	last.FootComment = strings.TrimSpace(v.LineComment + "\n" + v.FootComment + "\n" + last.FootComment)
	for j := 0; j < len(items); j += 2 {
		items[j].Value = plugin + "." + items[j].Value
	}
	ctx.Content = slices.Replace(ctx.Content, i, i+2, items...)
}

func keepSectionOwner(ctx, section *yaml.Node, plugin string) {
	if section == ctx || UserSource(plugin) == "" || sectionPlugin(plugin, section) == plugin {
		return
	}
	for i := 0; i < len(ctx.Content); i += 2 {
		if ctx.Content[i+1] == section {
			qualifySection(ctx, i, plugin)
			return
		}
	}
}

// RemoveContext deletes a context from the file.
func (c *Config) RemoveContext(name string) {
	remove(mapping(c.root(), "contexts", true), name)
	delete(c.Contexts, name)
	c.Order = slices.DeleteFunc(c.Order, func(n string) bool { return n == name })
}

// CheckName refuses a name for a new context that holds an =: it is NAME=value, often a password, typed
// where a context goes. The error does not repeat it.
func CheckName(name string) error {
	if strings.Contains(name, "=") {
		return errors.New("a context name can't contain =\nset a variable with `coswitch set NAME=VALUE`")
	}
	return nil
}

// SetContextKey writes description, extends, folder, confirm or expires.
func (c *Config) SetContextKey(context, key, value string) {
	ctx := mapping(mapping(c.root(), "contexts", true), context, true)
	if value == "" {
		remove(ctx, key)
		return
	}
	setScalar(ctx, key, value, key == "folder")
}

// SetDiscoverSessions writes discover.sessions, the SSO sessions discover reads.
func (c *Config) SetDiscoverSessions(names []string) {
	seq := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
	for _, n := range names {
		seq.Content = append(seq.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: n})
	}
	d := mapping(c.root(), "discover", true)
	for i := 0; i < len(d.Content); i += 2 {
		if d.Content[i].Value == "sessions" {
			seq.LineComment = d.Content[i+1].LineComment
			d.Content[i+1] = seq
			return
		}
	}
	d.Content = append(d.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "sessions"}, seq)
}

// parseOffered reads discover.offered: a map of account IDs to roles, or the list of account IDs
// (and "<id>/<cluster>") an earlier discover wrote.
func (c *Config) parseOffered(n *yaml.Node) error {
	c.Offered = map[string][]string{}
	switch n.Kind {
	case 0:
	case yaml.SequenceNode:
		for _, item := range n.Content {
			id, _, _ := strings.Cut(item.Value, "/")
			c.Offered[id] = nil
		}
	case yaml.MappingNode:
		for i := 0; i < len(n.Content); i += 2 {
			var roles []string
			if err := n.Content[i+1].Decode(&roles); err != nil {
				return c.errorf(n.Content[i+1], "discover.offered must map account IDs to roles, like `\"111111111111\": [ReadOnly]`")
			}
			c.Offered[n.Content[i].Value] = roles
		}
	default:
		if n.Tag != "!!null" {
			return c.errorf(n, "discover.offered must map account IDs to roles, like `\"111111111111\": [ReadOnly]`")
		}
	}
	return nil
}

// Offered is an account discover has shown, with the roles it had.
type Offered struct {
	Key   string // the account ID
	Label string // the account's name, written beside the ID
	Roles []string
}

// AddDiscoverOffered writes accounts into discover.offered, one per line with its name, replacing
// what an account had.
func (c *Config) AddDiscoverOffered(add []Offered) {
	d := mapping(c.root(), "discover", true)
	d.Style = 0 // block style: the lines carry comments
	m := mapping(d, "offered", false)
	if m == nil || m.Kind != yaml.MappingNode {
		old := m
		m = &yaml.Node{Kind: yaml.MappingNode}
		if old != nil && old.Kind == yaml.SequenceNode { // the list an earlier discover wrote
			for _, item := range old.Content {
				id, _, _ := strings.Cut(item.Value, "/")
				m.Content = append(m.Content, offeredKey(id), &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null", LineComment: item.LineComment})
			}
		}
		remove(d, "offered")
		d.Content = append(d.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "offered"}, m)
	}
	if c.Offered == nil {
		c.Offered = map[string][]string{}
	}
	for _, o := range add {
		roles := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle, LineComment: "# " + o.Label}
		for _, r := range o.Roles {
			roles.Content = append(roles.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: r})
		}
		c.Offered[o.Key] = o.Roles
		found := false
		for i := 0; i < len(m.Content); i += 2 {
			if m.Content[i].Value == o.Key {
				m.Content[i+1], found = roles, true
			}
		}
		if !found {
			m.Content = append(m.Content, offeredKey(o.Key), roles)
		}
	}
}

// offeredKey is quoted, so an ID with a leading zero stays a string.
func offeredKey(id string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Value: id, Style: yaml.DoubleQuotedStyle}
}

// Bytes is the file Save would write, after checking that it reads back.
func (c *Config) Bytes() ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	c.root()
	if err := enc.Encode(c.doc); err != nil {
		return nil, err
	}
	if _, err := Parse(c.Path, buf.Bytes()); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Save writes the config, after checking that what it writes reads back.
func (c *Config) Save() error {
	b, err := c.Bytes()
	if err != nil {
		return err
	}
	return safefile.Write(c.Path, b, 0o600)
}

func (c *Config) root() *yaml.Node {
	if c.doc == nil || len(c.doc.Content) == 0 {
		c.doc = &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
	}
	return c.doc.Content[0]
}

func mapping(n *yaml.Node, key string, create bool) *yaml.Node {
	for i := 0; i < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			v := n.Content[i+1]
			if v.Kind != yaml.MappingNode && create {
				*v = yaml.Node{Kind: yaml.MappingNode}
			}
			if create && v.Kind == yaml.MappingNode && len(v.Content) == 0 {
				v.Style &^= yaml.FlowStyle
			}
			return v
		}
	}
	if !create {
		return nil
	}
	v := &yaml.Node{Kind: yaml.MappingNode}
	n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, v)
	return v
}

func setScalar(n *yaml.Node, key, value string, asString bool) {
	val := &yaml.Node{Kind: yaml.ScalarNode, Value: value}
	// Keep versions like 3.10 and words like yes as strings, not numbers or booleans.
	var probe any
	if asString && yaml.Unmarshal([]byte(value), &probe) == nil {
		if _, isString := probe.(string); !isString {
			val.Style = yaml.DoubleQuotedStyle
		}
	}
	for i := 0; i < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			val.LineComment = n.Content[i+1].LineComment
			n.Content[i+1] = val
			return
		}
	}
	n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, val)
}

func remove(n *yaml.Node, key string) {
	for i := 0; i < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			n.Content = append(n.Content[:i], n.Content[i+2:]...)
			return
		}
	}
}

// Clear keeps an explicit absence when a parent supplies a value.
func (c *Config) Clear(context, full string) {
	ctx := mapping(mapping(c.root(), "contexts", true), context, true)
	section, key := ctx, full
	plugin, name, setting := strings.Cut(full, ".")
	if setting {
		others := slices.ContainsFunc(c.inherited(ctx, plugin), func(n string) bool { return n != name })
		section, key = c.settingAt(ctx, full)
		if section == ctx && Section(key, nil, nil) == plugin && others { // null on the plugin's name would leave them out too
			remove(ctx, key)
			section, key = mapping(ctx, plugin, true), name
		}
	}
	setScalar(section, key, "", true)
	for i := 0; i < len(section.Content); i += 2 {
		if section.Content[i].Value == key {
			cleared := null()
			cleared.LineComment = section.Content[i+1].LineComment
			section.Content[i+1] = cleared
		}
	}
	keepSectionOwner(ctx, section, plugin)
}

func null() *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"} }
