package x86

import (
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
)

// statement is a label, or an instruction or directive.
type statement struct {
	line  int
	text  string // as the compiler prints it: see print
	shown string // for messages
	label bool   // text is the name of a label
}

func (s statement) fail(reason string) error {
	return &asm.Error{Line: s.line, Text: s.shown, Reason: reason}
}

// split cuts text into statements at newlines and separators, without comments.
//
// The assemblers differ in what starts a comment. What one of them takes as a comment is always an
// error for the others, so that all of it is left out here.
func split(text string, line int, masm bool) ([]statement, error) {
	var out []statement
	var cur strings.Builder
	start, blank, braces := line, true, 0
	flush := func() {
		if t := strings.TrimSpace(cur.String()); t != "" {
			out = append(out, statement{line: start, text: t, shown: show(t)})
		}
		cur.Reset()
		start, blank, braces = line, true, 0
	}
	put := func(s string) {
		if blank && s != " " {
			start, blank = line, false
		}
		cur.WriteString(s)
	}
	fail := func(reason string) ([]statement, error) {
		return nil, statement{line: line, shown: show(strings.TrimSpace(cur.String()))}.fail(reason)
	}
	toEOL := func(i int) int {
		if n := strings.IndexByte(text[i:], '\n'); n >= 0 {
			return i + n
		}
		return len(text)
	}
	lineStart, block := true, false
	for i := 0; i < len(text); {
		c := text[i]
		first := lineStart
		if c != ' ' && c != '\t' && c != '\r' {
			lineStart = false
		}
		switch {
		case c == '\n':
			flush()
			line++
			start = line
			lineStart = true
			i++
		case c == '\r' || c == '\t' || c == '\f' || c == '\v':
			cur.WriteByte(' ')
			i++
		case strings.HasPrefix(text[i:], "/*"):
			end := strings.Index(text[i+2:], "*/")
			if end < 0 {
				return fail("comment without an end")
			}
			cur.WriteByte(' ')
			line += strings.Count(text[i:i+2+end], "\n")
			lineStart = first
			i += end + 4
		case strings.HasPrefix(text[i:], "//"),
			c == '#' && !masm, c == ';' && masm, c == '/' && first && !masm:
			i = toEOL(i)
		case c == ';':
			flush()
			i++
		case c == '"' || c == '\'' && masm:
			end := i + 1
			for end < len(text) && text[end] != c && text[end] != '\n' {
				if text[end] == '\\' && !masm {
					end++
				}
				end++
			}
			if end >= len(text) || text[end] != c {
				return fail("string without an end")
			}
			put(text[i : end+1])
			line += strings.Count(text[i:end+1], "\n")
			i = end + 1
		case c == '\'':
			end := i + 2
			if end <= len(text) && text[i+1] == '\\' {
				end++
			}
			if end > len(text) || strings.IndexByte(text[i:end], '\n') >= 0 {
				return fail("character without an end")
			}
			if end < len(text) && text[end] == '\'' {
				end++
			}
			put(text[i:end])
			i = end
		case masm && c == '{' && blank && !block && len(out) == 0:
			block = true
			i++
		case masm && c == '}' && block && braces == 0:
			flush()
			block = false
			i++
		case masm && c == '_' && (i == 0 || !isWord(text[i-1])) && keywordASM(text[i:]) > 0:
			flush()
			i += keywordASM(text[i:])
			for i < len(text) && (text[i] == ' ' || text[i] == '\t' || text[i] == '\r' || text[i] == '\n') {
				if text[i] == '\n' {
					line++
				}
				i++
			}
			start = line
			if i < len(text) && text[i] == '{' && !block {
				block = true
				i++
			}
		default:
			if c == '{' {
				braces++
			} else if c == '}' {
				braces--
			}
			put(text[i : i+1])
			i++
		}
	}
	flush()
	if block {
		return fail("block without an end")
	}
	return out, nil
}

// keywordASM is the length of the __asm or _asm that s starts with, or 0.
func keywordASM(s string) int {
	for _, k := range []string{"__asm", "_asm"} {
		if strings.HasPrefix(s, k) && (len(s) == len(k) || !isWord(s[len(k)])) {
			return len(k)
		}
	}
	return 0
}

// peel makes statements of their own of the labels before an instruction.
func peel(in []statement, masm bool) []statement {
	var out []statement
	for _, s := range in {
		for {
			name, rest := cutLabel(s.text, masm)
			if name == "" {
				break
			}
			out = append(out, statement{line: s.line, text: name, shown: s.shown, label: true})
			s.text = rest
		}
		if s.text != "" {
			out = append(out, s)
		}
	}
	return out
}

func cutLabel(s string, masm bool) (name, rest string) {
	n := 0
	for n < len(s) && isWord(s[n]) {
		n++
	}
	if n == 0 && s != "" && s[0] == '"' {
		if n = strings.IndexByte(s[1:], '"') + 2; n < 3 {
			return "", s
		}
	}
	after := strings.TrimLeft(s[n:], " ")
	if n == 0 || !strings.HasPrefix(after, ":") || masm && strings.HasPrefix(after, "::") {
		return "", s
	}
	return strings.Trim(s[:n], `"`), strings.TrimSpace(after[1:])
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isLetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

// isWord tells what names, mnemonics and numbers are made of.
func isWord(c byte) bool {
	return isDigit(c) || isLetter(c) || c == '_' || c == '.' || c == '$' || c == '@' || c == '?'
}

// show writes the operands of a Source as in a template.
func show(s string) string {
	var b strings.Builder
	for s != "" {
		if n, modifier, rest, ok := asm.CutPlaceholder(s); ok {
			b.WriteString("%" + modifier + itoa(n))
			s = rest
			continue
		}
		b.WriteByte(s[0])
		s = s[1:]
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// splitOperands cuts at the commas that are outside brackets and quotes.
func splitOperands(s string) ([]string, bool) {
	if strings.TrimSpace(s) == "" {
		return nil, true
	}
	var out []string
	var open []byte
	start := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '(', '[', '{':
			open = append(open, c)
		case ')', ']', '}':
			if len(open) == 0 || open[len(open)-1] != map[byte]byte{')': '(', ']': '[', '}': '{'}[c] {
				return nil, false
			}
			open = open[:len(open)-1]
		case '"':
			for i++; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' {
					i++
				}
			}
		case '\'':
			i++
			if i < len(s) && s[i] == '\\' {
				i++
			}
			if i+1 < len(s) && s[i+1] == '\'' {
				i++
			}
		case ',':
			if len(open) == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	out = append(out, strings.TrimSpace(s[start:]))
	return out, len(open) == 0
}
