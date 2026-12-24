package cli

import (
	"os"
	"path/filepath"
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

// literalWord is the value a parsed shell word expands to, as the shell would read it.
func literalWord(word *syntax.Word, home string) (string, error) {
	// Expansion has no command runner and sees only HOME, never the user's environment.
	return expand.Literal(&expand.Config{Env: expand.ListEnviron("HOME=" + home), NoUnset: true}, word)
}

// mentionsCoswitch says whether a guard looks for coswitch: a word of it is, or holds, "coswitch".
func mentionsCoswitch(guard *syntax.Stmt) bool {
	found := false
	syntax.Walk(guard, func(node syntax.Node) bool {
		if lit, ok := node.(*syntax.Lit); ok && strings.Contains(lit.Value, "coswitch") {
			found = true
		}
		return !found
	})
	return found
}

func isShellInitLine(line, shell, home string) bool {
	lang := syntax.LangBash
	if shell == "zsh" {
		lang = syntax.LangZsh
	}
	file, err := syntax.NewParser(syntax.Variant(lang)).Parse(strings.NewReader(line), "")
	if err != nil || len(file.Stmts) != 1 {
		return false
	}
	stmt := file.Stmts[0]
	// `[ -x "$(command -v coswitch)" ] && eval ...` is still the person's own line.
	if and, ok := stmt.Cmd.(*syntax.BinaryCmd); ok && and.Op == syntax.AndStmt && mentionsCoswitch(and.X) {
		stmt = and.Y
	}
	call, ok := stmt.Cmd.(*syntax.CallExpr)
	if !ok || len(call.Args) != 2 {
		return false
	}
	name, err := literalWord(call.Args[0], home)
	if err != nil {
		return false
	}
	parts := call.Args[1].Parts
	var statements []*syntax.Stmt
	switch name {
	case "eval":
		if len(parts) == 1 {
			if quoted, ok := parts[0].(*syntax.DblQuoted); ok {
				parts = quoted.Parts
			}
		}
		if len(parts) != 1 {
			return false
		}
		substitution, ok := parts[0].(*syntax.CmdSubst)
		if !ok {
			return false
		}
		statements = substitution.Stmts
	case "source", ".":
		if len(parts) != 1 {
			return false
		}
		substitution, ok := parts[0].(*syntax.ProcSubst)
		if !ok || substitution.Op != syntax.CmdIn {
			return false
		}
		statements = substitution.Stmts
	default:
		return false
	}
	if len(statements) != 1 {
		return false
	}
	init, ok := statements[0].Cmd.(*syntax.CallExpr)
	if !ok || len(init.Args) != 3 {
		return false
	}
	binary, err := literalWord(init.Args[0], home)
	if err != nil || filepath.Base(binary) != "coswitch" || (binary != "coswitch" && !filepath.IsAbs(binary)) {
		return false
	}
	command, err := literalWord(init.Args[1], home)
	if err != nil || command != "init" {
		return false
	}
	argument, err := literalWord(init.Args[2], home)
	return err == nil && argument == shell
}

func (a *app) bashSourcesRC() bool {
	raw, err := os.ReadFile(a.bashLoginPath())
	if err != nil {
		return false
	}
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(string(raw)), "")
	if err != nil {
		return false
	}
	found := false
	syntax.Walk(file, func(node syntax.Node) bool {
		if found {
			return false
		}
		switch n := node.(type) {
		case *syntax.FuncDecl, *syntax.Subshell, *syntax.CmdSubst:
			return false
		case *syntax.Stmt:
			return !n.Background
		case *syntax.CallExpr:
			if len(n.Args) != 2 {
				return true
			}
			command, err := literalWord(n.Args[0], a.home)
			if err != nil || (command != "source" && command != ".") {
				return true
			}
			target, err := literalWord(n.Args[1], a.home)
			found = err == nil && filepath.Clean(target) == filepath.Join(a.home, ".bashrc")
		}
		return true
	})
	return found
}
