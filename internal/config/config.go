// Package config reads and edits coswitch's config file: named contexts, each a map of plugins, each
// plugin a map of its keys.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	Confirm     bool
	Expires     time.Duration
	Settings    Settings
	Line        int
	Lines       map[string]int // the line of each setting
}

type Config struct {
	Path     string
	Exists   bool
	Contexts map[string]*Context
	Order    []string
	Regions  []string // discover.regions
	doc      *yaml.Node
}

// Context keys that are not plugins.
var contextKeys = map[string]bool{"description": true, "extends": true, "confirm": true, "expires": true}

// DefaultPath is $COSWITCH_CONFIG, or config.yaml in $XDG_CONFIG_HOME/coswitch (~/.config/coswitch).
func DefaultPath(home string) string {
	if p := os.Getenv("COSWITCH_CONFIG"); p != "" {
		return p
	}
	return filepath.Join(Dir(home), "config.yaml")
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

func (c *Config) parse(b []byte) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return fmt.Errorf("%s: %s", c.Path, strings.TrimPrefix(err.Error(), "yaml: "))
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
			var d struct{ Regions []string }
			if err := v.Decode(&d); err != nil {
				return c.errorf(v, "discover must look like `discover: {regions: [eu-west-1]}`")
			}
			c.Regions = d.Regions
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
		if contextKeys[pk.Value] {
			if pv.Kind != yaml.ScalarNode {
				return nil, c.errorf(pv, "%s.%s must be a single value", ctx.Name, pk.Value)
			}
			switch pk.Value {
			case "description":
				ctx.Description = pv.Value
			case "extends":
				ctx.Extends = pv.Value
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
		if pv.Kind != yaml.MappingNode {
			return nil, c.errorf(pv, "%s.%s must be a map of keys, like `%s: {key: value}` (`coswitch set` lists them)", ctx.Name, pk.Value, pk.Value)
		}
		for j := 0; j < len(pv.Content); j += 2 {
			kk, kv := pv.Content[j], pv.Content[j+1]
			full := pk.Value + "." + kk.Value
			if kv.Kind != yaml.ScalarNode {
				return nil, c.errorf(kv, "%s.%s must be a single value", ctx.Name, full)
			}
			ctx.Settings[full] = kv.Value
			ctx.Lines[full] = kk.Line
		}
	}
	return ctx, nil
}

// Resolve returns a context merged with what it extends, and its settings.
func (c *Config) Resolve(name string) (*Context, Settings, error) {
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
	s := Settings{}
	for i := len(chain) - 1; i >= 0; i-- {
		for k, v := range chain[i].Settings {
			s[k] = v
		}
	}
	// confirm and expires are inherited: a context extending a guarded one is guarded too.
	for _, ctx := range chain {
		merged.Confirm = merged.Confirm || ctx.Confirm
		if merged.Expires == 0 {
			merged.Expires = ctx.Expires
		}
	}
	return &merged, s, nil
}

// Set writes one setting into a context, creating the context and the plugin's map when needed.
// The file keeps its comments and order.
func (c *Config) Set(context, full, value string) {
	plugin, key, _ := strings.Cut(full, ".")
	ctx := mapping(mapping(c.root(), "contexts", true), context, true)
	setScalar(mapping(ctx, plugin, true), key, value, true)
}

// Unset removes one setting from a context, and the plugin's map when it is left empty.
func (c *Config) Unset(context, full string) {
	plugin, key, _ := strings.Cut(full, ".")
	ctx := mapping(mapping(c.root(), "contexts", true), context, true)
	if p := mapping(ctx, plugin, false); p != nil {
		remove(p, key)
		if len(p.Content) == 0 {
			remove(ctx, plugin)
		}
	}
}

// SetContextKey writes description, extends, confirm or expires.
func (c *Config) SetContextKey(context, key, value string) {
	ctx := mapping(mapping(c.root(), "contexts", true), context, true)
	if value == "" {
		remove(ctx, key)
		return
	}
	setScalar(ctx, key, value, false)
}

// Save writes the config, after checking that what it writes reads back.
func (c *Config) Save() error {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	c.root()
	if err := enc.Encode(c.doc); err != nil {
		return err
	}
	if _, err := Parse(c.Path, buf.Bytes()); err != nil {
		return err
	}
	return safefile.Write(c.Path, buf.Bytes(), 0o600)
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
