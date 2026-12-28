package arm64

import (
	"errors"
	"strings"

	"github.com/puffball1567/koichiro/internal/asm"
)

type statement struct {
	line int
	text string
}

// split cuts text into statements and takes the comments out. A semicolon separates statements, but on
// Darwin it starts a comment and %% separates.
func split(text string, line int, os asm.OS) ([]statement, error) {
	var list []statement
	var now strings.Builder
	start := line
	blank := true
	end := func() {
		if s := strings.TrimSpace(now.String()); s != "" {
			list = append(list, statement{start, s})
		}
		now.Reset()
		blank = true
	}
	fail := func(reason string) error {
		return &asm.Error{Line: line, Text: display(strings.TrimSpace(now.String())), Reason: reason}
	}
	toLineEnd := func(i int) int {
		if n := strings.IndexByte(text[i:], '\n'); n >= 0 {
			return i + n
		}
		return len(text)
	}
	for i := 0; i < len(text); {
		c := text[i]
		if c != ' ' && c != '\t' && blank {
			start = line
			if c == '#' {
				i = toLineEnd(i)
				continue
			}
		}
		switch {
		case c == '\n':
			end()
			line++
			i++
		case strings.HasPrefix(text[i:], "\r\n"):
			i++
		case strings.HasPrefix(text[i:], "//"), c == ';' && os == asm.Darwin:
			i = toLineEnd(i)
		case strings.HasPrefix(text[i:], "/*"):
			n := strings.Index(text[i+2:], "*/")
			if n < 0 {
				return nil, fail("a comment without an end")
			}
			line += strings.Count(text[i:i+2+n], "\n")
			now.WriteByte(' ')
			i += n + 4
		case c == ';':
			end()
			i++
		case strings.HasPrefix(text[i:], "%%") && os == asm.Darwin:
			end()
			i += 2
		case c == '"':
			n := i + 1
			for n < len(text) && text[n] != '"' && text[n] != '\n' {
				if text[n] == '\\' {
					n++
				}
				n++
			}
			if n >= len(text) || text[n] != '"' {
				return nil, fail("a string without an end")
			}
			blank = false
			now.WriteString(text[i : n+1])
			i = n + 1
		case c == '\'':
			n := i + 2
			if n > len(text) || text[i+1] == '\n' {
				return nil, fail("a character constant without a character")
			}
			if text[i+1] == '\\' {
				n++
			}
			if n > len(text) || text[n-1] == '\n' {
				return nil, fail("a character constant without a character")
			}
			if n < len(text) && text[n] == '\'' {
				n++
			}
			blank = false
			now.WriteString(text[i:n])
			i = n
		case c == '\\' || c < ' ' && c != '\t' || c == 0x7f:
			return nil, fail("a character that has no meaning here")
		default:
			blank = blank && (c == ' ' || c == '\t')
			now.WriteByte(c)
			i++
		}
	}
	end()
	return list, nil
}

// display turns the placeholders of bound operands back into what one writes in a template.
func display(text string) string {
	var b strings.Builder
	for text != "" {
		if n, modifier, rest, ok := asm.CutPlaceholder(text); ok {
			b.WriteString("%" + modifier + reader{}.RegName(asm.BoundReg(n))[1:])
			text = rest
			continue
		}
		b.WriteByte(text[0])
		text = text[1:]
	}
	return b.String()
}

func letter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '.' || c == '$'
}

func digit(c byte) bool { return c >= '0' && c <= '9' }

// scanner reads a statement from left to right.
type scanner struct {
	rest string
}

func (s *scanner) space() { s.rest = strings.TrimLeft(s.rest, " \t") }

// peek is the next character that is not space, or 0 at the end.
func (s *scanner) peek() byte {
	if s.space(); s.rest == "" {
		return 0
	}
	return s.rest[0]
}

func (s *scanner) take(token string) bool {
	s.space()
	rest, ok := strings.CutPrefix(s.rest, token)
	if ok {
		s.rest = rest
	}
	return ok
}

// word reads a name, or returns "" where none begins.
func (s *scanner) word() string {
	s.space()
	n := 0
	for n < len(s.rest) && (letter(s.rest[n]) || n > 0 && digit(s.rest[n])) {
		n++
	}
	word := s.rest[:n]
	s.rest = s.rest[n:]
	return word
}

// next is the name that comes next, in lower case, without taking it.
func (s *scanner) next() string {
	ahead := *s
	return strings.ToLower(ahead.word())
}

func (s *scanner) unread() error {
	if s.peek() == 0 {
		return errors.New("something is missing at the end")
	}
	return errors.New("cannot read " + quote(s.rest))
}

func quote(text string) string { return "`" + display(text) + "`" }
