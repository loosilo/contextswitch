package cli

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/loosilo/contextswitch/internal/ui"
)

// newPrompt reads in raw mode so the terminal never echoes a typed value. It draws a variable's value
// only while the form's rule says it is no secret, and dots from the first key that says it may be one.
type newPrompt struct {
	in    *bufio.Reader
	out   io.Writer
	width int
	// pasting is between the marks a terminal puts around a paste. byHand says the last line was ended
	// by an Enter of its own: outside those marks, with no other input waiting.
	pasting, byHand bool
}

// What follows Escape where a paste starts and where it ends.
const pasteStart, pasteEnd = "[200~", "[201~"

func (p *newPrompt) say(line string) {
	fmt.Fprint(p.out, strings.ReplaceAll(ansi.Wrap(line, p.width, ""), "\n", "\r\n")+"\r\n")
}

func (p *newPrompt) line(question string, variable bool) (string, error) {
	// Only the prompt for a value alone ends in = and says what the value is.
	name, alone := strings.CutSuffix(strings.TrimSpace(question), "=")
	if !alone {
		name = ""
	}
	hidden := false
	if ansi.StringWidth(question) >= p.width/2 && strings.TrimSpace(question) != "" {
		p.say(strings.TrimSpace(question))
		question = "  "
	}
	fmt.Fprint(p.out, question)
	// The mark that ended a paste may still be waiting: it is no input.
	if rest, _ := p.in.Peek(p.in.Buffered()); bytes.HasPrefix(rest, []byte("\x1b"+pasteEnd)) {
		p.drop(1 + len(pasteEnd))
	}
	waiting := p.in.Buffered() > 0
	var input []rune
	draw := func(entered bool) {
		shown := string(input)
		if variable {
			of, value, head := name, shown, ""
			if name == "" {
				if left, right, ok := assignment(shown); ok {
					of, value, head = left, right, left+"="
				} else if left, right, ok := strings.Cut(strings.TrimLeft(shown, " "), " "); ok {
					of, value, head = left, right, left+" " // "password hunter2", typed without its =
				}
			}
			// Once dots, dots until the line is empty again: the rule may let a longer value through.
			hidden = len(input) > 0 && (hidden || mayBeSecret(of, strings.Trim(value, `"'`)))
			if hidden {
				shown = head + strings.Repeat("•", len([]rune(value)))
			} else if at := ui.OpenSignIn(value); at >= 0 && !entered {
				shown = head + value[:at] + strings.Repeat("•", len([]rune(value[at:])))
			}
		}
		room := max(1, p.width-ansi.StringWidth(question)-1)
		fmt.Fprint(p.out, "\r\x1b[2K", question, ansi.TruncateLeft(shown, max(0, ansi.StringWidth(shown)-room), ""))
	}
	for {
		r, _, err := p.in.ReadRune()
		if err != nil {
			return "", exitError(2)
		}
		switch r {
		case '\r', '\n':
			p.byHand = !p.pasting && !waiting && p.in.Buffered() == 0
			draw(true)
			fmt.Fprint(p.out, "\r\n")
			return string(input), nil
		case 3, 4: // ctrl-c, ctrl-d
			fmt.Fprint(p.out, "\r\n")
			return "", exitError(2)
		case 8, 127:
			if len(input) > 0 {
				input = input[:len(input)-1]
			}
		case 21: // ctrl-u
			input = input[:0]
		case 27:
			// Editing keys and Option combinations arrive as Escape and more. None does anything here.
			if err := p.skipKey(); err != nil {
				return "", exitError(2)
			}
		default:
			if !unicode.IsPrint(r) || len(input) >= 65536 {
				continue
			}
			input = append(input, r)
		}
		if p.in.Buffered() == 0 {
			draw(false)
		}
	}
}

// skipKey reads what follows Escape, and notes where a paste starts and ends. Enter and ctrl-c pressed
// after Escape still count.
func (p *newPrompt) skipKey() error {
	next, err := p.in.ReadByte()
	switch {
	case err != nil:
		return err
	case next < ' ':
		return p.in.UnreadByte()
	case next != '[' && next != 'O':
		return nil
	}
	key := []byte{next}
	for {
		b, err := p.in.ReadByte()
		if err != nil {
			return err
		}
		if key = append(key, b); b >= '@' && b <= '~' {
			break
		}
	}
	switch string(key) {
	case pasteStart:
		p.pasting = true
	case pasteEnd:
		p.pasting = false
	}
	return nil
}

// drop forgets the first n bytes that are waiting. A paste may begin or end in them.
func (p *newPrompt) drop(n int) {
	rest, _ := p.in.Peek(n)
	start, end := bytes.LastIndex(rest, []byte("\x1b"+pasteStart)), bytes.LastIndex(rest, []byte("\x1b"+pasteEnd))
	if start != end {
		p.pasting = start > end
	}
	_, _ = p.in.Discard(n) // they were just peeked, so this cannot fail
}

// pasted says whether lines of NAME=value are already waiting: they were pasted with the one just read.
func (p *newPrompt) pasted() bool {
	rest, _ := p.in.Peek(p.in.Buffered())
	return bytes.ContainsRune(rest, '=')
}

func (p *newPrompt) yes(question string) (bool, error) {
	for {
		// Drawn as a variable is: a paste can put one here.
		answer, err := p.line(question+" [Y/n] ", true)
		if err != nil {
			return false, err
		}
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "", "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
		if strings.Contains(answer, "=") {
			p.say("That line was not added. Answer y or n first, then add it.")
		}
	}
}

// sure is yes for the question that writes. What was waiting before it was drawn is no answer, and
// neither is anything pasted.
func (p *newPrompt) sure(question string) (bool, error) {
	for {
		p.drop(p.in.Buffered())
		yes, err := p.yes(question)
		if err != nil || !yes || p.byHand {
			return yes, err
		}
	}
}
