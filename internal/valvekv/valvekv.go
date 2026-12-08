// Package valvekv reads Valve KeyValues text files as used for Source 2
// localization (resource/localization/*/*_<language>.txt).
//
// Only what those files use is supported: quoted keys and values, nested
// blocks, "//" comments and an optional [$CONDITION] after a value. Values are
// returned raw, escapes and all, so a writer can splice them back byte for
// byte; Unescape gives the text the game shows.
package valvekv

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf16"
)

// Pair is one "key" "value" leaf.
type Pair struct {
	Path  string // names of the enclosing blocks joined by "/", e.g. "lang/Tokens"
	Key   string
	Value string // raw, as between the quotes in the file
	Cond  string // e.g. "[$WIN32]", empty if none
	Line  int    // 1-based line of the key
}

// File is a parsed document: its leaves in file order.
type File struct {
	Pairs []Pair
}

// Parse decodes a UTF-8 (optionally with BOM) or UTF-16LE (with BOM) document.
func Parse(data []byte) (*File, error) {
	p := &parser{s: decode(data), line: 1}
	f := &File{}
	var path []string
	for {
		tok, err := p.next()
		if err != nil {
			return nil, err
		}
		switch tok.kind {
		case tEOF:
			if len(path) > 0 {
				return nil, fmt.Errorf("line %d: block %q is not closed", p.line, strings.Join(path, "/"))
			}
			return f, nil
		case tClose:
			if len(path) == 0 {
				return nil, fmt.Errorf("line %d: unexpected }", tok.line)
			}
			path = path[:len(path)-1]
		case tString:
			nt, err := p.next()
			if err != nil {
				return nil, err
			}
			switch nt.kind {
			case tOpen:
				path = append(path, tok.text)
			case tString:
				pr := Pair{Path: strings.Join(path, "/"), Key: tok.text, Value: nt.text, Line: tok.line}
				if c := p.peekCond(); c != "" {
					pr.Cond = c
				}
				f.Pairs = append(f.Pairs, pr)
			default:
				return nil, fmt.Errorf("line %d: key %q has no value", tok.line, tok.text)
			}
		default:
			return nil, fmt.Errorf("line %d: unexpected %s", tok.line, tok.kind)
		}
	}
}

func decode(b []byte) string {
	if len(b) >= 2 && b[0] == 0xff && b[1] == 0xfe {
		u := make([]uint16, (len(b)-2)/2)
		for i := range u {
			u[i] = uint16(b[2+2*i]) | uint16(b[3+2*i])<<8
		}
		return string(utf16.Decode(u))
	}
	return string(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")))
}

type kind int

const (
	tEOF kind = iota
	tString
	tOpen
	tClose
	tCond
)

func (k kind) String() string {
	return [...]string{"end of file", "string", "{", "}", "condition"}[k]
}

type token struct {
	kind kind
	text string
	line int
}

type parser struct {
	s    string
	i    int
	line int
}

// skip moves past whitespace and comments.
func (p *parser) skip() {
	for p.i < len(p.s) {
		switch c := p.s[p.i]; {
		case c == '\n':
			p.line++
			p.i++
		case c == ' ' || c == '\t' || c == '\r':
			p.i++
		case strings.HasPrefix(p.s[p.i:], "//"):
			for p.i < len(p.s) && p.s[p.i] != '\n' {
				p.i++
			}
		default:
			return
		}
	}
}

func (p *parser) next() (token, error) {
	p.skip()
	if p.i >= len(p.s) {
		return token{kind: tEOF, line: p.line}, nil
	}
	line := p.line
	switch c := p.s[p.i]; c {
	case '{':
		p.i++
		return token{kind: tOpen, line: line}, nil
	case '}':
		p.i++
		return token{kind: tClose, line: line}, nil
	case '[':
		end := strings.IndexByte(p.s[p.i:], ']')
		if end < 0 {
			return token{}, fmt.Errorf("line %d: unterminated condition", line)
		}
		t := p.s[p.i : p.i+end+1]
		p.i += end + 1
		return token{kind: tCond, text: t, line: line}, nil
	case '"':
		start := p.i + 1
		for j := start; j < len(p.s); j++ {
			switch p.s[j] {
			case '\\':
				j++
				if j < len(p.s) && p.s[j] == '\n' {
					p.line++
				}
			case '\n':
				p.line++
			case '"':
				p.i = j + 1
				return token{kind: tString, text: p.s[start:j], line: line}, nil
			}
		}
		return token{}, fmt.Errorf("line %d: unterminated string", line)
	default:
		return token{}, fmt.Errorf("line %d: unquoted token at %q", line, snippet(p.s[p.i:]))
	}
}

// peekCond consumes a [$CONDITION] that follows a value on the same line.
func (p *parser) peekCond() string {
	i := p.i
	for i < len(p.s) && (p.s[i] == ' ' || p.s[i] == '\t') {
		i++
	}
	if i >= len(p.s) || p.s[i] != '[' {
		return ""
	}
	p.i = i
	t, err := p.next()
	if err != nil {
		return ""
	}
	return t.text
}

func snippet(s string) string {
	if len(s) > 20 {
		s = s[:20]
	}
	return s
}

// Unescape resolves \" \' \\ \n \t. Any other backslash is kept as is.
func Unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		switch s[i+1] {
		case '"', '\'', '\\':
			b.WriteByte(s[i+1])
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		default:
			b.WriteByte('\\')
			b.WriteByte(s[i+1])
		}
		i++
	}
	return b.String()
}
