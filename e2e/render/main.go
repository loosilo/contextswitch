// render turns a raw terminal recording (expect's log_file) into what the terminal showed.
//
// It is a small terminal emulator: printable text, \r \n \b \t, cursor moves (CSI A B C D G H f d),
// erasing (CSI J K X P), the alternate screen (CSI ?1049 h/l); colors and other modes are ignored. A line
// "@@FRAME name@@" in the recording (written by e2e/demo/lib.tcl) saves what the screen shows at that
// point as name.txt in the output directory.
//
//	go run ./e2e/render <recording> <outdir>
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type screen struct {
	lines    [][]rune
	row, col int
	top      int // first line of the current view (for the main screen, where text scrolls)
	rows     int
}

func (s *screen) ensure(r int) {
	for len(s.lines) <= r {
		s.lines = append(s.lines, nil)
	}
}

func (s *screen) put(ch rune) {
	s.ensure(s.row)
	line := s.lines[s.row]
	for len(line) <= s.col {
		line = append(line, ' ')
	}
	line[s.col] = ch
	s.lines[s.row] = line
	s.col++
}

func (s *screen) newline() {
	s.row++
	if s.row-s.top >= s.rows {
		s.top = s.row - s.rows + 1
	}
	s.ensure(s.row)
}

func (s *screen) eraseLine(mode int) {
	s.ensure(s.row)
	line := s.lines[s.row]
	switch mode {
	case 0:
		if s.col < len(line) {
			s.lines[s.row] = line[:s.col]
		}
	case 1:
		for i := 0; i < s.col && i < len(line); i++ {
			line[i] = ' '
		}
	case 2:
		s.lines[s.row] = nil
	}
}

func (s *screen) eraseDown() {
	s.eraseLine(0)
	if s.row+1 < len(s.lines) {
		s.lines = s.lines[:s.row+1]
	}
}

// view is what the terminal shows now: its last rows lines.
func (s *screen) view() string {
	var out []string
	for i := s.top; i < len(s.lines) && i < s.top+s.rows; i++ {
		out = append(out, strings.TrimRight(string(s.lines[i]), " "))
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n") + "\n"
}

var csi = regexp.MustCompile(`^\x1b\[([?<>=]?)([0-9;:]*)[ $]?([@-~])`)
var marker = regexp.MustCompile(`^@@FRAME ([a-z0-9-]+)@@\r?\n?`)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: render <recording> <outdir>")
		os.Exit(2)
	}
	if err := os.MkdirAll(os.Args[2], 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	data, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	rows := 34
	primary := &screen{rows: rows}
	alt := &screen{rows: rows}
	cur := primary
	in := string(data)
	for len(in) > 0 {
		if m := marker.FindStringSubmatch(in); m != nil {
			txt := cur.view()
			os.WriteFile(filepath.Join(os.Args[2], m[1]+".txt"), []byte(txt), 0o644)
			in = in[len(m[0]):]
			continue
		}
		if m := csi.FindStringSubmatch(in); m != nil {
			n := func(i, def int) int {
				parts := strings.Split(m[2], ";")
				if i < len(parts) && parts[i] != "" {
					v, _ := strconv.Atoi(parts[i])
					return v
				}
				return def
			}
			switch m[1] + m[3] {
			case "A":
				cur.row = max(cur.top, cur.row-n(0, 1))
			case "B":
				cur.row += n(0, 1)
				cur.ensure(cur.row)
			case "C":
				cur.col += n(0, 1)
			case "D":
				cur.col = max(0, cur.col-n(0, 1))
			case "G":
				cur.col = n(0, 1) - 1
			case "H", "f":
				cur.row, cur.col = cur.top+n(0, 1)-1, n(1, 1)-1
				cur.ensure(cur.row)
			case "J":
				if n(0, 0) == 2 {
					cur.lines, cur.row, cur.col, cur.top = nil, 0, 0, 0
				} else {
					cur.eraseDown()
				}
			case "K":
				cur.eraseLine(n(0, 0))
			case "d":
				cur.row = cur.top + n(0, 1) - 1
				cur.ensure(cur.row)
			case "X":
				for i := 0; i < n(0, 1); i++ {
					cur.put(' ')
				}
				cur.col -= n(0, 1)
			case "P":
				cur.ensure(cur.row)
				if line := cur.lines[cur.row]; cur.col < len(line) {
					end := min(len(line), cur.col+n(0, 1))
					cur.lines[cur.row] = append(line[:cur.col:cur.col], line[end:]...)
				}
			case "?h":
				if m[2] == "1049" {
					alt.lines, alt.row, alt.col, alt.top = nil, 0, 0, 0
					cur = alt
				}
			case "?l":
				if m[2] == "1049" {
					cur = primary
				}
			}
			in = in[len(m[0]):]
			continue
		}
		r := []rune(in[:min(len(in), 4)])[0]
		size := len(string(r))
		switch {
		case r == '\x1b':
			// Other escapes (OSC titles, charset): skip to their end.
			if strings.HasPrefix(in, "\x1b]") {
				end := strings.IndexAny(in, "\x07")
				if st := strings.Index(in, "\x1b\\"); st >= 0 && (end < 0 || st < end) {
					end = st + 1
				}
				if end < 0 {
					end = len(in) - 1
				}
				size = end + 1
			} else {
				size = 2
			}
		case r == '\r':
			cur.col = 0
		case r == '\n':
			cur.newline()
		case r == '\b':
			cur.col = max(0, cur.col-1)
		case r == '\t':
			cur.col = (cur.col/8 + 1) * 8
		case r < ' ' || r == 0x7f:
		default:
			cur.put(r)
		}
		in = in[size:]
	}
}
