package cfront

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/puffball1567/koichiro/internal/clang"
)

const (
	ckMacroDefinition = 501
	recordMacros      = 1 // the option of a parse that keeps the macro definitions
)

// asmStatement is an asm statement as written. libclang gives the expressions of the operands and
// nothing else, so the rest is read from the text.
type asmStatement struct {
	template string
	extended bool // it has a list of operands, also an empty one
	isGoto   bool
	outputs  []asmWritten
	inputs   []asmWritten
	clobbers []string
	labels   []string
}

var asmQualifiers = []string{"goto", "volatile", "__volatile__", "__volatile", "inline", "__inline__", "__inline"}

type asmWritten struct{ name, constraint string }

type asmToken struct {
	text   string
	at     int
	string bool // a literal without a prefix, or a raw one; text is its content
	broken string
}

// readAsmStatement reads the statement that text starts with, up to its closing parenthesis. macro
// gives the text an object-like macro stands for, or errNoMacro.
func readAsmStatement(text string, macro func(name string) (string, error)) (s asmStatement, err error) {
	p := asmParser{text: text, macro: macro}
	if first := p.next(); first.string || !slices.Contains(asmKeywords, first.text) {
		return s, errors.New("its text is not in the source at this place")
	}
	t := p.expanded()
	for ; !t.string && t.text != "("; t = p.expanded() {
		if t.broken != "" {
			return s, errors.New(t.broken)
		} else if !slices.Contains(asmQualifiers, t.text) {
			return s, errors.New("its text cannot be read")
		}
		s.isGoto = s.isGoto || t.text == "goto"
	}
	t = p.expanded()
	s.template, t, err = p.literal(t)
	if err != nil {
		return s, err
	}
	for part := 0; t.text != ")" || t.string; part++ {
		if t.string || t.text != ":" || part > 3 || part == 3 && !s.isGoto {
			return s, errors.New("its text cannot be read")
		}
		s.extended = true
		t = p.expanded()
		for t.string || t.text != ":" && t.text != ")" {
			switch part {
			case 0, 1:
				var o asmWritten
				if o, t, err = p.operand(t); err != nil {
					return s, err
				}
				if part == 0 {
					s.outputs = append(s.outputs, o)
				} else {
					s.inputs = append(s.inputs, o)
				}
			case 2:
				var name string
				if name, t, err = p.literal(t); err != nil {
					return s, err
				}
				s.clobbers = append(s.clobbers, name)
			case 3:
				if t.string || !isIdentifier(t.text) || p.isMacro(t.text) {
					return s, errors.New("its labels cannot be read")
				}
				s.labels = append(s.labels, t.text)
				t = p.expanded()
			}
			if t.string || t.text != "," {
				break
			}
			if t = p.expanded(); !t.string && (t.text == ")" || t.text == ":") {
				return s, errors.New("its text cannot be read")
			}
		}
	}
	if s.isGoto != (len(s.labels) > 0) {
		return s, errors.New("its labels cannot be read")
	}
	return s, nil
}

type asmParser struct {
	text    string
	at      int
	macro   func(string) (string, error)
	spliced int // the macros replaced so far
}

// expanded gives the next token after replacing macros.
func (p *asmParser) expanded() asmToken {
	for {
		t := p.next()
		if t.string || !isIdentifier(t.text) || slices.Contains(asmQualifiers, t.text) {
			return t
		}
		body, err := p.macro(t.text)
		switch {
		case err == errNoMacro:
			return t
		case err != nil:
			return asmToken{at: t.at, broken: err.Error()}
		case p.spliced > 100: // one that leads back to itself
			return asmToken{at: t.at, broken: "the macro '" + t.text + "' in its text cannot be read"}
		}
		p.spliced++
		p.text, p.at = body+"\n"+p.text[p.at:], 0
	}
}

func (p *asmParser) isMacro(name string) bool {
	_, err := p.macro(name)
	return err != errNoMacro
}

// operand reads [name] "constraint" (expression). Of the expression only the end is looked for.
func (p *asmParser) operand(t asmToken) (o asmWritten, next asmToken, err error) {
	bad := errors.New("its operands cannot be read")
	if !t.string && t.text == "[" {
		name, end := p.next(), p.next()
		if name.string || !isIdentifier(name.text) || p.isMacro(name.text) || end.string || end.text != "]" {
			return o, next, bad
		}
		o.name = name.text
		t = p.expanded()
	}
	o.constraint, t, err = p.literal(t)
	if err != nil {
		return o, next, err
	}
	if t.string || t.text != "(" {
		return o, next, bad
	}
	for depth := 1; depth > 0; {
		switch t = p.next(); {
		case t.text == "" && !t.string:
			return o, next, bad
		case t.string:
		case t.text == "(":
			depth++
		case t.text == ")":
			depth--
		}
	}
	return o, p.expanded(), nil
}

// literal joins the string literals from t on.
func (p *asmParser) literal(t asmToken) (s string, next asmToken, err error) {
	some := false
	for {
		switch {
		case t.broken != "":
			return "", t, errors.New(t.broken)
		case t.string:
			s += t.text
		case isIdentifier(t.text):
			return "", t, errors.New("'" + t.text + "' in its text cannot be read")
		default:
			if !some {
				return "", t, errors.New("its text cannot be read")
			}
			return s, t, nil
		}
		some = true
		t = p.expanded()
	}
}

// next gives the next token; the empty text is the end, or something that is not C.
func (p *asmParser) next() asmToken {
	s := p.text
	for p.at < len(s) {
		rest := s[p.at:]
		switch {
		case strings.ContainsRune(spaces+"\v\f", rune(rest[0])):
			p.at++
			continue
		case strings.HasPrefix(rest, "\\\n"), strings.HasPrefix(rest, "\\\r\n"):
			p.at += strings.IndexByte(rest, '\n') + 1
			continue
		case strings.HasPrefix(rest, "//"):
			if end := strings.IndexByte(rest, '\n'); end >= 0 && !strings.HasSuffix(strings.TrimRight(rest[:end], "\r"), `\`) {
				p.at += end
				continue
			}
			return asmToken{at: p.at, broken: "its text cannot be read"}
		case strings.HasPrefix(rest, "/*"):
			end := strings.Index(rest[2:], "*/")
			if end < 0 {
				return asmToken{at: p.at, broken: "its text cannot be read"}
			}
			p.at += end + 4
			continue
		}
		break
	}
	at := p.at
	if at >= len(s) {
		return asmToken{at: at}
	}
	end := at
	for end < len(s) && (s[end] == '_' || isAlphaNumeric(s[end]) || s[end] >= 0x80) {
		end++
	}
	word := s[at:end]
	if end < len(s) && s[end] == '"' && (word == "" || strings.HasSuffix(word, "R") || slices.Contains([]string{"L", "u", "U", "u8"}, word)) {
		return p.quoted(word, end)
	}
	switch {
	case word != "":
		p.at = end
	case s[at] == '\'':
		for end++; end < len(s) && s[end] != '\'' && s[end] != '\n'; end++ {
			if s[end] == '\\' {
				end++
			}
		}
		p.at = min(end+1, len(s))
	case s[at] == '#': // a directive inside of the statement, or an operator of a macro
		return asmToken{at: at, broken: "its text depends on the preprocessor"}
	default:
		p.at++
	}
	return asmToken{text: s[at:p.at], at: at}
}

func (p *asmParser) quoted(prefix string, open int) asmToken {
	fail := func(reason string) asmToken { return asmToken{at: open, broken: reason} }
	s := p.text
	if prefix == "R" {
		delimiter, _, ok := strings.Cut(s[open+1:], "(")
		if !ok || len(delimiter) > 16 {
			return fail("its text cannot be read")
		}
		from := open + 2 + len(delimiter)
		length := strings.Index(s[from:], ")"+delimiter+`"`)
		if length < 0 {
			return fail("its text cannot be read")
		}
		p.at = from + length + len(delimiter) + 2
		return asmToken{text: s[from : from+length], at: open, string: true}
	}
	if prefix != "" {
		return fail("its text has a string literal with a prefix")
	}
	end := open + 1
	for end < len(s) && s[end] != '"' && s[end] != '\n' {
		if s[end] == '\\' {
			end++
			if end < len(s) && s[end] == '\r' {
				end++
			}
		}
		end++
	}
	if end >= len(s) || s[end] != '"' {
		return fail("its text cannot be read")
	}
	p.at = end + 1
	text, ok := unquoteC(s[open+1 : end])
	if !ok {
		return fail("its text has an escape that cannot be read")
	}
	return asmToken{text: text, at: open, string: true}
}

// unquoteC replaces the escapes of a string literal of C.
func unquoteC(s string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			i++
			continue
		}
		i++
		if i >= len(s) {
			return "", false
		}
		c := s[i]
		i++
		if at := strings.IndexByte(`abfnrtve\'"?`, c); at >= 0 {
			b.WriteByte("\a\b\f\n\r\t\v\x1b\\'\"?"[at])
			continue
		}
		digits := 0
		number := func(base, most int) (uint64, bool) {
			from := i
			for i < len(s) && digits < most {
				if _, err := strconv.ParseUint(s[i:i+1], base, 8); err != nil {
					break
				}
				i++
				digits++
			}
			v, err := strconv.ParseUint(s[from:i], base, 32)
			return v, err == nil
		}
		switch {
		case c == '\n':
		case c == '\r' && i < len(s) && s[i] == '\n':
			i++
		case c >= '0' && c <= '7':
			i--
			v, ok := number(8, 3)
			if !ok || v > 0xff {
				return "", false
			}
			b.WriteByte(byte(v))
		case c == 'x':
			v, ok := number(16, 8)
			if !ok || v > 0xff {
				return "", false
			}
			b.WriteByte(byte(v))
		case c == 'u' || c == 'U':
			want := map[byte]int{'u': 4, 'U': 8}[c]
			v, ok := number(16, want)
			if !ok || digits != want || !utf8.ValidRune(rune(v)) {
				return "", false
			}
			b.WriteRune(rune(v))
		default:
			return "", false
		}
	}
	return b.String(), true
}

var errNoMacro = errors.New("not a macro")

// asmText gives the text of the file from an asm statement on. For a statement a macro makes, that is
// the text in the definition of the macro, where parameters are the names that stand for arguments.
func (ctx *fnCtx) asmText(c clang.CXCursor) (text string, parameters []string, ok bool) {
	var toks []clang.CXToken
	var n uint32
	tokenize(ctx.tu, clang.Clang_getCursorExtent(c), &toks, &n)
	if n == 0 {
		return "", nil, false
	}
	at := clang.Clang_getTokenLocation(ctx.tu, toks[0])
	word := clang.Clang_getTokenSpelling(ctx.tu, toks[0])
	disposeTokens(ctx.tu, toks, n)
	file := clang.Clang_getFile(ctx.tu, clang.FileOf(at))
	if file == nil || !slices.Contains(asmKeywords, word) {
		return "", nil, false
	}
	var size uint64
	all := clang.Clang_getFileContents(ctx.tu, file, &size)
	from := clang.OffsetOf(at)
	if from >= len(all) || !strings.HasPrefix(all[from:], word) {
		return "", nil, false
	}
	definition, end := logicalLine(all, from)
	parameters, inMacro := macroParameters(definition)
	if inMacro {
		return all[from:end], parameters, true
	}
	// a statement that is written at this place starts there
	if ctx.fromMacro(c) || clang.StartOffset(c) != from {
		return "", nil, false
	}
	return all[from:], nil, true
}

// logicalLine is the line around at, joined with those that a backslash continues, up to at.
func logicalLine(text string, at int) (before string, end int) {
	continued := func(i int) bool { // the line end at i
		return strings.HasSuffix(strings.TrimRight(text[:i], "\r"), `\`)
	}
	from := at
	for from > 0 && (text[from-1] != '\n' || continued(from-1)) {
		from--
	}
	for end = at; end < len(text) && (text[end] != '\n' || continued(end)); end++ {
	}
	return text[from:at], end
}

// macroParameters reads the beginning of a #define.
func macroParameters(line string) (parameters []string, ok bool) {
	line, ok = strings.CutPrefix(strings.TrimLeft(line, " \t"), "#")
	if !ok {
		return nil, false
	}
	line, ok = strings.CutPrefix(strings.TrimLeft(line, " \t"), "define")
	if !ok {
		return nil, false
	}
	line = strings.TrimLeft(line, " \t")
	name := strings.IndexFunc(line, func(r rune) bool { return r != '_' && (r > 0x7f || !isAlphaNumeric(byte(r))) })
	if name < 0 || line[name] != '(' {
		return nil, true
	}
	list, _, _ := strings.Cut(line[name+1:], ")")
	for _, p := range strings.Split(list, ",") {
		parameters = append(parameters, strings.Trim(p, spaces+`\`))
	}
	return append(parameters, "__VA_ARGS__"), true
}

// macroText gives the text an object-like macro of the translation unit stands for.
func (ctx *fnCtx) macroText(name string) (string, error) {
	if ctx.macros == nil {
		ctx.macros = ctx.readMacros()
	}
	bodies, ok := ctx.macros[name]
	if !ok {
		return "", errNoMacro
	}
	if len(bodies) != 1 {
		return "", errors.New("the macro '" + name + "' in its text has more than one definition")
	}
	if strings.HasPrefix(bodies[0], "(") || strings.Contains(bodies[0], "\x00") {
		return "", errors.New("the macro '" + name + "' in its text cannot be read")
	}
	return bodies[0], nil
}

// readMacros gives the different texts of every macro, without its name. A second parse is needed,
// because the first keeps no macros.
func (ctx *fnCtx) readMacros() map[string][]string {
	macros := map[string][]string{}
	index := clang.Clang_createIndex(0, 0)
	defer clang.Clang_disposeIndex(index)
	tu := clang.Clang_parseTranslationUnit(index, ctx.path, ctx.args, nil, recordMacros)
	if tu == nil {
		return macros
	}
	defer clang.Clang_disposeTranslationUnit(tu)
	texts := map[string]string{}
	visitChildren(clang.Clang_getTranslationUnitCursor(tu), func(c, _ clang.CXCursor, _ any) clang.CXChildVisitResult {
		if c.Kind != ckMacroDefinition {
			return clang.CvrContinue
		}
		name := clang.Clang_getCursorSpelling(c)
		file := clang.FileOf(clang.Clang_getCursorLocation(c))
		body := "\x00" // of a macro without a file, as those of the compiler
		if f := clang.Clang_getFile(tu, file); file != "" && f != nil {
			if !has(texts, file) {
				var size uint64
				texts[file] = clang.Clang_getFileContents(tu, f, &size)
			}
			if from, to := clang.StartOffset(c)+len(name), clang.EndOffset(c); from <= to && to <= len(texts[file]) {
				body = texts[file][from:to]
			}
		}
		if !slices.Contains(macros[name], body) {
			macros[name] = append(macros[name], body)
		}
		return clang.CvrContinue
	}, nil)
	return macros
}

// parseAssembly reads the asm statement at c.
func (ctx *fnCtx) parseAssembly(c clang.CXCursor) (asmStatement, error) {
	text, parameters, ok := ctx.asmText(c)
	if !ok {
		return asmStatement{}, errors.New("its text is not in the source at this place")
	}
	return readAsmStatement(text, func(name string) (string, error) {
		if slices.Contains(parameters, name) {
			return "", errors.New("the argument of a macro is part of its text")
		}
		return ctx.macroText(name)
	})
}

// blockText gives the instructions of a block in the syntax of Microsoft, without the keywords and
// braces around them. places has what to write for the names at some offsets of the file.
func (ctx *fnCtx) blockText(c clang.CXCursor, places map[int]string) (string, error) {
	unread := errors.New("its text is not in the source at this place")
	file := clang.Clang_getFile(ctx.tu, clang.FileOf(clang.Clang_getCursorLocation(c)))
	from, to := clang.StartOffset(c), clang.EndOffset(c)
	if file == nil {
		return "", unread
	}
	var size uint64
	all := clang.Clang_getFileContents(ctx.tu, file, &size)
	if from >= to || to > len(all) {
		return "", unread
	}
	keywords := []string{"_asm", "__asm", "__asm__"}
	if before, _ := logicalLine(all, from); strings.HasPrefix(strings.TrimSpace(before), "#") {
		return "", unread
	}
	var b strings.Builder
	depth, written, statements := 0, 0, 0
	for i := from; i < to; {
		rest := all[i:to]
		line := strings.IndexByte(rest, '\n')
		if line < 0 {
			line = len(rest)
		}
		switch ch := all[i]; {
		case strings.HasPrefix(rest, "//"), ch == ';' && statements > 0:
			i += line
		case strings.HasPrefix(rest, "/*"):
			end := strings.Index(rest, "*/")
			if end < 0 {
				return "", unread
			}
			b.WriteString(" " + strings.Repeat("\n", strings.Count(rest[:end], "\n")))
			i += end + 2
		case ch == '{' || ch == '}':
			if ch == '{' {
				depth++
			} else {
				depth--
			}
			b.WriteByte('\n')
			i++
		case ch == '#' || ch == '\\' || ch == '"' || ch == '\'':
			return "", errors.New("its text cannot be read")
		case ch == '_' || isAlphaNumeric(ch) || ch >= 0x80:
			end := i
			for end < to && (all[end] == '_' || isAlphaNumeric(all[end]) || all[end] >= 0x80) {
				end++
			}
			word := all[i:end]
			place, isPlace := places[i]
			switch {
			case slices.Contains(keywords, word):
				statements++
				b.WriteByte('\n')
			case statements == 0:
				return "", unread
			case isPlace:
				written++
				b.WriteString(place)
			default:
				if !isDigit(ch) {
					if _, err := ctx.macroText(word); err != errNoMacro {
						return "", errors.New("the macro '" + word + "' in its text cannot be read")
					}
				}
				b.WriteString(word)
			}
			i = end
		default:
			b.WriteByte(ch)
			i++
		}
	}
	if depth != 0 || written != len(places) {
		return "", unread
	}
	return b.String(), nil
}
