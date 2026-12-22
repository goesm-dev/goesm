package parts

import (
	"fmt"
	"strings"
)

// The tokens of the TypeScript goesm generates. Splitting a module needs
// the bounds of its top-level statements and the names each one mentions,
// not a syntax tree; esbuild's parser has no public one, and the statements
// are written by goesm's lowering, one after the other from the first
// column.

type tokenKind uint8

const (
	ident tokenKind = iota // an identifier or a keyword
	punct
	literal // a number, a string, a regular expression or the text of a template
)

type token struct {
	kind       tokenKind
	start, end int
}

// operators are the punctuators of more than one character, the longest
// first. "${" opens an expression in a template, which "}" closes.
var operators = []string{
	">>>=",
	"...", "===", "!==", "**=", "<<=", ">>=", ">>>", "&&=", "||=", "??=",
	"=>", "==", "!=", "<=", ">=", "&&", "||", "??", "?.", "++", "--", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<", ">>", "**",
}

// beforeRegexp are the keywords after which "/" starts a regular
// expression.
var beforeRegexp = map[string]bool{
	"return": true, "typeof": true, "instanceof": true, "in": true, "of": true, "new": true, "delete": true,
	"void": true, "throw": true, "case": true, "do": true, "else": true, "await": true, "yield": true,
}

func isIdentStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '$' || c >= 0x80
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// scan returns the tokens of src, without the comments.
func scan(src string) ([]token, error) {
	toks := make([]token, 0, len(src)/4)
	var templates []int // for each template expression that is open, the braces open in it
	fail := func(i int, what string) error {
		return fmt.Errorf("line %d: %s", 1+strings.Count(src[:i], "\n"), what)
	}
	// template scans the text of a template from i on, to its end or to
	// the next expression.
	template := func(start, i int) (int, error) {
		for i < len(src) {
			switch {
			case src[i] == '\\':
				i += 2
			case src[i] == '`':
				toks = append(toks, token{literal, start, i + 1})
				return i + 1, nil
			case strings.HasPrefix(src[i:], "${"):
				toks = append(toks, token{literal, start, i}, token{punct, i, i + 2})
				templates = append(templates, 0)
				return i + 2, nil
			default:
				i++
			}
		}
		return i, fail(start, "template without an end")
	}
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case strings.HasPrefix(src[i:], "//"):
			n := strings.IndexByte(src[i:], '\n')
			if n < 0 {
				n = len(src) - i
			}
			i += n
		case strings.HasPrefix(src[i:], "/*"):
			n := strings.Index(src[i+2:], "*/")
			if n < 0 {
				return nil, fail(i, "comment without an end")
			}
			i += n + 4
		case isIdentStart(c):
			start := i
			for i < len(src) && (isIdentStart(src[i]) || isDigit(src[i])) {
				i++
			}
			toks = append(toks, token{ident, start, i})
		case isDigit(c) || c == '.' && i+1 < len(src) && isDigit(src[i+1]):
			start := i
			hex := strings.HasPrefix(src[i:], "0x") || strings.HasPrefix(src[i:], "0X")
			for i < len(src) && (isIdentStart(src[i]) || isDigit(src[i]) || src[i] == '.' ||
				(src[i] == '+' || src[i] == '-') && !hex && (src[i-1] == 'e' || src[i-1] == 'E')) {
				i++
			}
			toks = append(toks, token{literal, start, i})
		case c == '"' || c == '\'':
			start := i
			for i++; i < len(src) && src[i] != c; i++ {
				if src[i] == '\\' {
					i++
				} else if src[i] == '\n' {
					return nil, fail(start, "string without an end")
				}
			}
			if i >= len(src) {
				return nil, fail(start, "string without an end")
			}
			i++
			toks = append(toks, token{literal, start, i})
		case c == '`':
			var err error
			if i, err = template(i, i+1); err != nil {
				return nil, err
			}
		case c == '/' && regexpAt(src, toks):
			start := i
			class := false
			for i++; i < len(src) && src[i] != '\n' && (class || src[i] != '/'); i++ {
				switch src[i] {
				case '\\':
					i++
				case '[':
					class = true
				case ']':
					class = false
				}
			}
			if i >= len(src) || src[i] != '/' {
				return nil, fail(start, "regular expression without an end")
			}
			for i++; i < len(src) && isIdentStart(src[i]); i++ {
			}
			toks = append(toks, token{literal, start, i})
		default:
			if n := len(templates); n > 0 {
				switch c {
				case '{':
					templates[n-1]++
				case '}':
					if templates[n-1] == 0 {
						toks = append(toks, token{punct, i, i + 1})
						templates = templates[:n-1]
						var err error
						if i, err = template(i+1, i+1); err != nil {
							return nil, err
						}
						continue
					}
					templates[n-1]--
				}
			}
			n := 1
			for _, op := range operators {
				if strings.HasPrefix(src[i:], op) {
					n = len(op)
					break
				}
			}
			toks = append(toks, token{punct, i, i + n})
			i += n
		}
	}
	if len(templates) > 0 {
		return nil, fail(len(src), "template without an end")
	}
	return toks, nil
}

// regexpAt reports whether a "/" after toks starts a regular expression: it
// divides after a value.
func regexpAt(src string, toks []token) bool {
	if len(toks) == 0 {
		return true
	}
	last := toks[len(toks)-1]
	text := src[last.start:last.end]
	switch last.kind {
	case ident:
		return beforeRegexp[text]
	case literal:
		return false
	}
	return text != ")" && text != "]" && text != "}"
}
