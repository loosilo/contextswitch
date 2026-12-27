package ui

import (
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// palette colours text for a dark or a light terminal, and not at all under NO_COLOR. Each colour
// has a 256-colour value for each background, since yellow that reads on dark is unreadable on
// white. Here uses it.
type palette struct{ dark bool }

func (p palette) shade(dark, light int) int {
	if p.dark {
		return dark
	}
	return light
}

// paint colours text, and colours it again after any reset inside it.
func (p palette) paint(color int, text string) string {
	if os.Getenv("NO_COLOR") != "" {
		return text
	}
	prefix := fmt.Sprintf("\033[38;5;%dm", color)
	return prefix + strings.ReplaceAll(text, "\033[0m", "\033[0m"+prefix) + reset()
}

func (p palette) red(text string) string    { return p.paint(p.shade(203, 160), text) }
func (p palette) green(text string) string  { return p.paint(p.shade(114, 28), text) }
func (p palette) yellow(text string) string { return p.paint(p.shade(179, 130), text) }

// cyan is coswitch's own colour, the disc of its mark: "this terminal is here".
func (p palette) cyan(text string) string { return p.paint(p.shade(45, 31), text) }

// grey is for the bar of a terminal that has no context.
func (p palette) grey(text string) string { return p.paint(p.shade(240, 246), text) }

func reset() string {
	if os.Getenv("NO_COLOR") != "" {
		return ""
	}
	return "\033[0m"
}

func bold(s string) string {
	if os.Getenv("NO_COLOR") != "" {
		return s
	}
	return "\033[1m" + s + reset()
}

func clip(s string, n int) string { return ansi.Truncate(s, max(0, n), "…") }

// ClipMiddle shortens s by its middle: two values that part only at their ends still look different.
func ClipMiddle(s string, n int) string {
	w := ansi.StringWidth(s)
	if w <= n || n < 4 {
		return clip(s, n)
	}
	tail := (n - 1) / 3
	end := ansi.TruncateLeft(s, w-tail, "")
	if ansi.StringWidth(end) > tail { // a wide character where the cut falls is kept whole: drop it
		end = ansi.TruncateLeft(s, w-tail+1, "")
	}
	return ansi.Truncate(s, n-1-ansi.StringWidth(end), "") + "…" + end
}

// clipStart is ClipMiddle for what two values start with: an address keeps its scheme://, so that what is
// left of it still reads as one, and not as a name before an @.
func clipStart(s string, n int) string {
	w := ansi.StringWidth(s)
	scheme, rest, address := strings.Cut(s, "://")
	kept := ansi.StringWidth(scheme + "://…")
	if !address || w <= n || n < kept {
		return ClipMiddle(s, n)
	}
	end := ansi.TruncateLeft(rest, ansi.StringWidth(rest)-(n-kept), "")
	if ansi.StringWidth(end) > n-kept { // as in ClipMiddle
		end = ansi.TruncateLeft(rest, ansi.StringWidth(rest)-(n-kept)+1, "")
	}
	return scheme + "://…" + end
}

// ClipAgainst shortens s, which is read against other, so that where the two part can be read in it:
// what is cut is what they share. A difference too long for the room shows its beginning.
func ClipAgainst(s, other string, n int) string {
	if ansi.StringWidth(s) <= n {
		return s
	}
	a, b := []rune(s), []rune(other)
	p, q := 0, 0 // the runes they share at the start and at the end
	for p < min(len(a), len(b)) && a[p] == b[p] {
		p++
	}
	for q < min(len(a), len(b))-p && a[len(a)-1-q] == b[len(b)-1-q] {
		q++
	}
	inWord := func(v []rune, i int) bool { return i >= 0 && i < len(v) && !strings.ContainsRune("/.-_:@=&?,; ", v[i]) }
	// Whole words read better than the letters that differ, where there is room for them.
	wp, wq := p, q
	for inWord(a, wp-1) && (inWord(a, wp) || inWord(b, wp)) {
		wp--
	}
	for inWord(a, len(a)-wq) && (inWord(a, len(a)-wq-1) || inWord(b, len(b)-wq-1)) {
		wq--
	}
	for _, kept := range [][2]int{{wp, wq}, {p, q}} {
		head, differs, tail := string(a[:kept[0]]), string(a[kept[0]:len(a)-kept[1]]), string(a[len(a)-kept[1]:])
		hw, tw := ansi.StringWidth(head), ansi.StringWidth(tail)
		if room := n - ansi.StringWidth(differs); room >= min(hw, 1)+min(tw, 1) {
			// The shorter side stays whole and the longer one gives the room, down to a third of it.
			short := min(hw, tw, max(room/2, room-max(1, min(max(hw, tw), room/3))))
			if hw <= tw {
				return clipStart(head, short) + differs + ClipMiddle(tail, room-short)
			}
			return clipStart(head, room-short) + differs + ClipMiddle(tail, short)
		}
	}
	head := string(a[:p])
	head = clipStart(head, min(ansi.StringWidth(head), n/3))
	return head + ClipMiddle(string(a[p:]), n-ansi.StringWidth(head))
}

func pad(s string, n int) string { return s + strings.Repeat(" ", max(0, n-ansi.StringWidth(s))) }
