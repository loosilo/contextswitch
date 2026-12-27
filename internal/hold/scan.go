package hold

import "strings"

// A token is a word of a line, or one of the marks between commands.
type token struct {
	text string
	mark bool
}

// open and closed are how commands marks a subshell's beginning and end; no word can be either.
const open, closed = "\x00(", "\x00)"

// scan reads a line as a shell would, as far as telling its commands apart needs: quotes are honoured,
// what a file is read from or written to is left out, and what runs inside $( ), backticks and <( ) is
// returned beside the words. An unfinished quote takes the rest of the line with it.
func scan(line string) (toks []token, subs []string) {
	var (
		word     strings.Builder
		have     bool // a word is being read, even an empty one
		skip     int  // words to leave out: what follows a redirection
		delimits bool // the next word ends a heredoc
		quoted   bool // the word being read had a quote in it
		heredocs []heredoc
	)
	end := func() {
		if !have {
			return
		}
		switch {
		case delimits:
			heredocs[len(heredocs)-1].end, heredocs[len(heredocs)-1].quoted = word.String(), quoted
			delimits = false
		case skip > 0:
			skip--
		default:
			toks = append(toks, token{text: word.String()})
		}
		word.Reset()
		have, quoted = false, false
	}
	add := func(s string) { word.WriteString(s); have = true }
	mark := func(s string) { end(); skip = 0; toks = append(toks, token{s, true}) }
	// substitution reads the command that starts at line[i:] and ends at the matching ")".
	substitution := func(i int) int {
		n := closing(line[i:])
		subs = append(subs, line[i:i+n])
		add("$()")
		return i + n + 1
	}
	// expansion reads a $( ), $(( )), ${ } or backticks at i, and says where it ends.
	expansion := func(i int) (int, bool) {
		rest := line[i:]
		switch {
		case strings.HasPrefix(rest, "$(("):
			n := closing(line[i+2:])
			add("$(())")
			return i + 2 + n + 2, true
		case strings.HasPrefix(rest, "$("):
			return substitution(i + 2), true
		case strings.HasPrefix(rest, "${"):
			n := strings.IndexByte(rest, '}')
			if n < 0 {
				n = len(rest) - 1
			}
			subs = append(subs, inside(rest[2:n])...)
			add(rest[:n+1])
			return i + n + 1, true
		case rest[0] == '`':
			n := strings.IndexByte(rest[1:], '`')
			if n < 0 {
				n = len(rest) - 1
			}
			subs = append(subs, rest[1:1+n])
			add("$()")
			return i + n + 2, true
		}
		return i, false
	}
	for i := 0; i < len(line); {
		c := line[i]
		if next, ok := expansion(i); ok {
			i = next
			continue
		}
		switch c {
		case ' ', '\t', '\r':
			end()
			i++
		case '\n':
			end()
			mark("\n")
			i++
			for _, h := range heredocs {
				body, n := h.body(line[min(i, len(line)):])
				if !h.quoted {
					subs = append(subs, inside(body)...)
				}
				i += n
			}
			heredocs = nil
		case '#':
			if have {
				add("#")
				i++
				continue
			}
			for i < len(line) && line[i] != '\n' {
				i++
			}
		case '\\':
			if i+1 < len(line) && line[i+1] != '\n' {
				add(line[i+1 : i+2])
				quoted = true
			}
			i += 2
		case '\'':
			n := strings.IndexByte(line[i+1:], '\'')
			if n < 0 {
				n = len(line) - i - 1
			}
			add(line[i+1 : i+1+n])
			quoted = true
			i += n + 2
		case '"':
			add("")
			quoted = true
			for i++; i < len(line) && line[i] != '"'; {
				if next, ok := expansion(i); ok {
					i = next
					continue
				}
				if line[i] == '\\' && i+1 < len(line) && strings.IndexByte("$`\"\\\n", line[i+1]) >= 0 {
					i++
					if line[i] == '\n' {
						i++
						continue
					}
				}
				add(line[i : i+1])
				i++
			}
			i++
		case '$':
			if i+1 < len(line) && line[i+1] == '\'' { // $'...', where a backslash escapes a quote
				add("")
				quoted = true
				for i += 2; i < len(line) && line[i] != '\''; i++ {
					if line[i] == '\\' && i+1 < len(line) {
						i++
					}
					add(line[i : i+1])
				}
				i++
				continue
			}
			add("$")
			i++
		case '<', '>':
			if i+1 < len(line) && line[i+1] == '(' {
				i = substitution(i + 2)
				continue
			}
			if have && strings.Trim(word.String(), "0123456789") == "" { // 2>file
				word.Reset()
				have = false
			}
			end()
			rest := line[i:]
			switch {
			case strings.HasPrefix(rest, "<<<"):
				i, skip = i+3, 1
			case strings.HasPrefix(rest, "<<"):
				i += 2
				strip := i < len(line) && line[i] == '-'
				if strip {
					i++
				}
				heredocs = append(heredocs, heredoc{strip: strip})
				delimits = true
			default:
				for i < len(line) && strings.IndexByte("<>&|", line[i]) >= 0 {
					i++
				}
				skip = 1
			}
		case ';', '&', '|', '(', ')':
			if c == '&' && i+1 < len(line) && line[i+1] == '>' { // &>file
				end()
				for i++; i < len(line) && line[i] == '>'; i++ {
				}
				skip = 1
				continue
			}
			if c == '(' && i+1 < len(line) && line[i+1] == '(' && (!have && (len(toks) == 0 || toks[len(toks)-1].mark || toks[len(toks)-1].text == "for")) {
				i += 1 + closing(line[i+1:]) + 1 // (( arithmetic ))
				continue
			}
			two := line[i:min(i+2, len(line))]
			switch two {
			case "&&", "||", "|&", ";;", ";&":
				mark(two)
				i += 2
			default:
				mark(two[:1])
				i++
			}
		default:
			add(line[i : i+1])
			i++
		}
	}
	end()
	return toks, subs
}

// closing is how far into s the ")" stands that closes a "(" before it; len(s) when none does.
func closing(s string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '\'':
			if n := strings.IndexByte(s[i+1:], '\''); n >= 0 {
				i += n + 1
			}
		case '"':
			for i++; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' {
					i++
				}
			}
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return i
			}
			depth--
		}
	}
	return len(s)
}

// inside are the commands $( ) and backticks run in text that is otherwise only read.
func inside(text string) []string {
	var out []string
	for i := 0; i < len(text); i++ {
		switch {
		case text[i] == '\\':
			i++
		case strings.HasPrefix(text[i:], "$(") && !strings.HasPrefix(text[i:], "$(("):
			n := closing(text[i+2:])
			out = append(out, text[i+2:i+2+n])
			i += 2 + n
		case text[i] == '`':
			if n := strings.IndexByte(text[i+1:], '`'); n >= 0 {
				out = append(out, text[i+1:i+1+n])
				i += n + 1
			}
		}
	}
	return out
}

type heredoc struct {
	end           string
	strip, quoted bool
}

// body is the lines of a heredoc at the start of s, and how much of s it takes, its end included.
func (h heredoc) body(s string) (string, int) {
	for at := 0; at < len(s); {
		line, _, _ := strings.Cut(s[at:], "\n")
		next := at + len(line) + 1
		if h.strip {
			line = strings.TrimLeft(line, "\t")
		}
		if line == h.end {
			return s[:at], min(next, len(s))
		}
		at = next
	}
	return s, len(s)
}

// commands cuts tokens into the simple commands of a line, leaving out what runs nothing: a [[ test ]]
// stays one, the patterns of a case and the body of a function being defined are passed over.
func commands(toks []token) [][]string {
	var (
		out   [][]string
		cur   []string
		test  bool // inside [[ ]]
		cases int
	)
	flush := func() {
		if len(cur) > 0 {
			out = append(out, cur)
			cur = nil
		}
	}
	// pattern passes over the pattern of a case's branch, to its ")"; false at esac.
	pattern := func(i int) int {
		for i < len(toks) && toks[i].mark && toks[i].text == "\n" {
			i++
		}
		if i < len(toks) && !toks[i].mark && toks[i].text == "esac" {
			cases--
			return i + 1
		}
		for i < len(toks) && !(toks[i].mark && toks[i].text == ")") {
			i++
		}
		return i + 1
	}
	// body passes over a function's body, which starts at i or after newlines.
	body := func(i int) int {
		for i < len(toks) && toks[i].mark && toks[i].text == "\n" {
			i++
		}
		depth := 0
		for ; i < len(toks); i++ {
			switch t := toks[i]; {
			case t.text == "{" && !t.mark || t.text == "(" && t.mark:
				depth++
			case t.text == "}" && !t.mark || t.text == ")" && t.mark:
				depth--
			}
			if depth <= 0 {
				return i + 1
			}
		}
		return i
	}
	is := func(i int, mark string) bool { return i < len(toks) && toks[i].mark && toks[i].text == mark }
	for i := 0; i < len(toks); {
		t := toks[i]
		switch {
		case test:
			cur = append(cur, t.text)
			test = t.text != "]]"
			i++
		case !t.mark && t.text == "[[":
			cur, test = append(cur, t.text), true
			i++
		case !t.mark && t.text == "case" && len(cur) == 0:
			for i < len(toks) && !(toks[i].text == "in" && !toks[i].mark) {
				i++
			}
			cases++
			i = pattern(i + 1)
		case !t.mark && t.text == "esac" && len(cur) == 0 && cases > 0:
			cases--
			i++
		case !t.mark && t.text == "function" && len(cur) == 0:
			i += 2
			if is(i, "(") && is(i+1, ")") {
				i += 2
			}
			i = body(i)
		case t.mark && (t.text == ";;" || t.text == ";&") && cases > 0:
			flush()
			i = pattern(i + 1)
		case t.mark && t.text == "(" && len(cur) == 1 && is(i+1, ")"): // name() { ... }
			cur = nil
			i = body(i + 2)
		case t.mark:
			flush()
			switch t.text {
			case "(":
				out = append(out, []string{open})
			case ")":
				out = append(out, []string{closed})
			}
			i++
		default:
			cur = append(cur, t.text)
			i++
		}
	}
	flush()
	return out
}

// quoteAll writes words so that scan reads them back as they are.
func quoteAll(words []string) string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
	}
	return strings.Join(out, " ")
}

// fields are the words of a git alias.
func fields(s string) []string {
	toks, _ := scan(s)
	var out []string
	for _, t := range toks {
		out = append(out, t.text)
	}
	return out
}
