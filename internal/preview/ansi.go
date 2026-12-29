package preview

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/alexrlocke/rexide/internal/picker"
)

// ParseANSI converts text with ANSI colour codes, such as the output of bat,
// to lines of spans. It keeps the foreground colour and bold, and drops all
// other escape sequences. Tabs expand to the next multiple of tab columns.
//
// Colours have the form that [picker.Span] describes. Palette colours stay as
// palette numbers, so they follow the theme of the terminal.
func ParseANSI(data []byte, tab int) [][]picker.Span {
	text := strings.TrimRight(string(data), "\n")
	var out [][]picker.Span
	var fg string
	var bold bool
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimRight(line, "\r")
		spans := []picker.Span{} // [] in JSON for an empty line, not null
		var cur strings.Builder
		col := 0
		flush := func() {
			if cur.Len() == 0 {
				return
			}
			s := picker.Span{Text: cur.String(), Fg: fg, Bold: bold}
			if n := len(spans); n > 0 && spans[n-1].Fg == s.Fg && spans[n-1].Bold == s.Bold {
				spans[n-1].Text += s.Text
			} else {
				spans = append(spans, s)
			}
			cur.Reset()
		}
		for i := 0; i < len(line); {
			c := line[i]
			if c == 0x1b && i+1 < len(line) && line[i+1] == '[' {
				j := i + 2
				for j < len(line) && (line[j] < 0x40 || line[j] > 0x7e) {
					j++
				}
				if j < len(line) && line[j] == 'm' {
					flush()
					fg, bold = sgr(line[i+2:j], fg, bold)
				}
				i = j + 1
				continue
			}
			if c == 0x1b {
				// Skip any other escape sequence, such as OSC or a charset
				// selection.
				j := i + 1
				for j < len(line) && line[j] != 0x07 && line[j] != '\\' {
					j++
				}
				i = j + 1
				continue
			}
			if c == '\t' {
				n := tab - col%tab
				cur.WriteString(strings.Repeat(" ", n))
				col += n
				i++
				continue
			}
			if c < 0x20 || c == 0x7f {
				cur.WriteByte('?')
				col++
				i++
				continue
			}
			cur.WriteByte(c)
			if c < 0x80 || c >= 0xc0 {
				col++
			}
			i++
		}
		flush()
		out = append(out, spans)
	}
	return out
}

// sgr applies the parameters of an SGR escape sequence to the current colour
// and weight, and returns the new ones.
func sgr(params string, fg string, bold bool) (string, bool) {
	if params == "" {
		return "", false
	}
	ps := strings.Split(params, ";")
	for i := 0; i < len(ps); i++ {
		n, _ := strconv.Atoi(ps[i])
		switch {
		case n == 0:
			fg, bold = "", false
		case n == 1:
			bold = true
		case n == 22:
			bold = false
		case n == 39:
			fg = ""
		case n >= 30 && n <= 37:
			fg = strconv.Itoa(n - 30)
		case n >= 90 && n <= 97:
			fg = strconv.Itoa(n - 90 + 8)
		case n == 38 && i+1 < len(ps):
			switch ps[i+1] {
			case "2":
				if i+4 < len(ps) {
					r, _ := strconv.Atoi(ps[i+2])
					g, _ := strconv.Atoi(ps[i+3])
					b, _ := strconv.Atoi(ps[i+4])
					fg = fmt.Sprintf("#%02x%02x%02x", r, g, b)
					i += 4
				}
			case "5":
				if i+2 < len(ps) {
					fg = ps[i+2]
					i += 2
				}
			}
		case n == 48 && i+1 < len(ps):
			// Drop background colours and their arguments.
			if ps[i+1] == "2" {
				i += 4
			} else if ps[i+1] == "5" {
				i += 2
			}
		}
	}
	return fg, bold
}
