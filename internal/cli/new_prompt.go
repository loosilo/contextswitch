package cli

import (
	"bufio"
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
}

func (p newPrompt) say(line string) {
	fmt.Fprint(p.out, strings.ReplaceAll(ansi.Wrap(line, p.width, ""), "\n", "\r\n")+"\r\n")
}

func (p newPrompt) line(question string, variable bool) (string, error) {
	// The prompt for a whole line is blank; the one for a value alone is its name.
	name := strings.TrimSuffix(strings.TrimSpace(question), "=")
	hidden := false
	if ansi.StringWidth(question) >= p.width/2 && strings.TrimSpace(question) != "" {
		p.say(strings.TrimSpace(question))
		question = "  "
	}
	fmt.Fprint(p.out, question)
	var input []rune
	draw := func() {
		shown := string(input)
		if variable {
			of, value, head := name, shown, ""
			if name == "" {
				if left, right, ok := assignment(shown); ok {
					of, value, head = left, right, left+"="
				}
			}
			// Once dots, dots until the line is empty again: the rule may let a longer value through.
			hidden = len(input) > 0 && (hidden || of != "PATH" && ui.HoldsSecret(of, strings.Trim(value, `"'`)))
			if hidden {
				shown = head + strings.Repeat("•", len([]rune(value)))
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
			draw()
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
			// Terminals send editing keys as escape sequences. Ignore those here.
			if next, err := p.in.ReadByte(); err != nil || next != '[' && next != 'O' {
				return "", exitError(2)
			}
			for {
				b, err := p.in.ReadByte()
				if err != nil {
					return "", exitError(2)
				}
				if b >= '@' && b <= '~' {
					break
				}
			}
			continue
		default:
			if !unicode.IsPrint(r) || len(input) >= 65536 {
				continue
			}
			input = append(input, r)
		}
		if p.in.Buffered() == 0 {
			draw()
		}
	}
}

func (p newPrompt) yes(question string) (bool, error) {
	for {
		answer, err := p.line(question+" [Y/n] ", false)
		if err != nil {
			return false, err
		}
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "", "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
	}
}
