package config

import (
	"os"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// Readable is the file at path as far as it can be read. Tab offers from it, so it checks nothing and asks
// nothing of a plugin: a mistake in one context takes nothing from the others. A context that cannot be read
// has its name and description alone, and a file that is missing or is not YAML has none. It is never saved.
func Readable(path string) *Config {
	c := &Config{Path: path, Contexts: map[string]*Context{}}
	b, err := os.ReadFile(path)
	if err != nil {
		return c
	}
	var file struct {
		Contexts yaml.Node
	}
	if yaml.Unmarshal(b, &file) != nil || file.Contexts.Kind != yaml.MappingNode {
		return c
	}
	for i := 0; i+1 < len(file.Contexts.Content); i += 2 {
		k, v := file.Contexts.Content[i], file.Contexts.Content[i+1]
		if k.Value == "" || strings.ContainsFunc(k.Value, unicode.IsControl) || c.Contexts[k.Value] != nil {
			continue // a shell reads Tab's answers line by line
		}
		ctx, err := c.parseContext(k, v)
		if err != nil {
			var said struct{ Description yaml.Node }
			_ = v.Decode(&said) // a context that is no map has no description
			ctx = &Context{Name: k.Value, Description: said.Description.Value}
		}
		c.Contexts[k.Value], c.Order = ctx, append(c.Order, k.Value)
	}
	return c
}
