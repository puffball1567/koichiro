package strip

import "strings"

// contracts are the annotations that say something about the function below them and can stand one
// after the other in a comment.
var contracts = map[string]bool{"@frees": true, "@borrows": true, "@moves": true, "@adopts": true, "@owns": true,
	"@must_use": true, "@nothrow": true, "@longjmps": true, "@longjmps_to": true, "@unique": true, "@distinct": true,
	"@counted_by": true, "@invalidates": true, "@preserves": true, "@returns_into": true}

// Contracts takes a comment such as `@owns @borrows(p)` apart, so that each annotation is read with its
// own argument. Only what follows a contract directly, or behind a comma or on the next line, begins
// another one: words in between are prose, and so is all that comes after them. A comment that holds one
// annotation or none is returned as it is.
func Contracts(body string) []string {
	var all []string
	for {
		end := contractEnd(body)
		if end < 0 {
			break
		}
		rest := strings.TrimLeft(body[end:], " \t\r\n\v\f,*")
		if len(rest) == len(body)-end || contractEnd(rest) < 0 {
			break
		}
		all = append(all, body[:end])
		body = rest
	}
	return append(all, body)
}

// Argument returns whether the parentheses in the text of an annotation are its argument, for those
// that can also stand without one: in `@owns the result (see p)` they are not.
func Argument(keyword, body string) bool {
	switch keyword {
	case "@owns", "@must_use", "@nothrow", "@longjmps":
		return strings.HasPrefix(strings.TrimLeft(strings.TrimPrefix(body, keyword), " \t\r\n\v\f"), "(")
	}
	return true
}

// contractEnd returns where the contract at the beginning of a text ends, with its argument, or -1.
func contractEnd(s string) int {
	if !strings.HasPrefix(s, "@") {
		return -1
	}
	end := 1
	for end < len(s) && (s[end] == '_' || s[end] >= 'a' && s[end] <= 'z') {
		end++
	}
	if !contracts[s[:end]] {
		return -1
	}
	open := end + len(s[end:]) - len(strings.TrimLeft(s[end:], " \t\r\n\v\f"))
	if open == len(s) || s[open] != '(' {
		return end
	}
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return -1 // it is not closed
}
