package config

import (
	"os"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// Listed is the contexts of the file at path in its order, each with its name and description alone.
// It is what Tab offers, so it asks nothing of a plugin and checks nothing else: a mistake in one context
// takes no name away. A file that is missing or is not YAML has none.
func Listed(path string) []Context {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var file struct {
		Contexts yaml.Node
	}
	if yaml.Unmarshal(b, &file) != nil || file.Contexts.Kind != yaml.MappingNode {
		return nil
	}
	var out []Context
	for i := 0; i+1 < len(file.Contexts.Content); i += 2 {
		name := file.Contexts.Content[i].Value
		if name == "" || strings.ContainsFunc(name, unicode.IsControl) {
			continue // a shell reads Tab's answers line by line
		}
		var ctx struct{ Description yaml.Node }
		_ = file.Contexts.Content[i+1].Decode(&ctx) // a context that is no map has no description
		out = append(out, Context{Name: name, Description: ctx.Description.Value})
	}
	return out
}
