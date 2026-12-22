// Package sourcemap builds the generated-TypeScript -> original-.go source map
// (Source Map v3) that goesm attaches to every generated module.
//
// goesm only produces this first hop. esbuild reads it from the generated
// file's sourceMappingURL comment and composes it into the final
// JavaScript -> .go map, so final map emission stays esbuild's job.
package sourcemap

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Mapping maps a generated position to an original position. All lines and
// columns are 0-based; columns are UTF-16 code units as the spec requires.
type Mapping struct {
	GenLine, GenCol int
	Source          int
	SrcLine, SrcCol int
}

// Builder collects sources and mappings.
type Builder struct {
	sources  []string
	contents []string
	srcIndex map[string]int
	lines    map[int][]string // per source: lines, for byte->UTF-16 column conversion
	Mappings []Mapping
}

func NewBuilder() *Builder {
	return &Builder{srcIndex: map[string]int{}, lines: map[int][]string{}}
}

// AddSource registers a source file and returns its index.
func (b *Builder) AddSource(name, content string) int {
	if i, ok := b.srcIndex[name]; ok {
		return i
	}
	i := len(b.sources)
	b.sources = append(b.sources, name)
	b.contents = append(b.contents, content)
	b.srcIndex[name] = i
	return i
}

// SourceIndex returns the index of a registered source.
func (b *Builder) SourceIndex(name string) (int, bool) {
	i, ok := b.srcIndex[name]
	return i, ok
}

// UTF16Col converts a 1-based byte column on a 1-based line of source i
// (as reported by go/token) into a 0-based UTF-16 column.
func (b *Builder) UTF16Col(i, line, byteCol int) int {
	if byteCol < 1 { // unknown column (a //line directive without one)
		return 0
	}
	lines, ok := b.lines[i]
	if !ok {
		lines = strings.Split(b.contents[i], "\n")
		b.lines[i] = lines
	}
	if line-1 < 0 || line-1 >= len(lines) {
		return byteCol - 1
	}
	l := lines[line-1]
	if byteCol-1 > len(l) {
		return byteCol - 1
	}
	return UTF16Len(l[:byteCol-1])
}

// UTF16Len returns the length of s in UTF-16 code units.
func UTF16Len(s string) int {
	n := 0
	for _, r := range s {
		if r == utf8.RuneError {
			n++
			continue
		}
		n += len(utf16.Encode([]rune{r}))
	}
	return n
}

// Add records a mapping.
func (b *Builder) Add(m Mapping) { b.Mappings = append(b.Mappings, m) }

type mapJSON struct {
	Version        int      `json:"version"`
	File           string   `json:"file,omitempty"`
	Sources        []string `json:"sources"`
	SourcesContent []string `json:"sourcesContent"`
	Names          []string `json:"names"`
	Mappings       string   `json:"mappings"`
}

// JSON encodes the map.
func (b *Builder) JSON(file string) []byte {
	ms := append([]Mapping(nil), b.Mappings...)
	sort.SliceStable(ms, func(i, j int) bool {
		if ms[i].GenLine != ms[j].GenLine {
			return ms[i].GenLine < ms[j].GenLine
		}
		return ms[i].GenCol < ms[j].GenCol
	})
	var sb strings.Builder
	line, prevCol, prevSrc, prevSrcLine, prevSrcCol := 0, 0, 0, 0, 0
	first := true
	for _, m := range ms {
		for line < m.GenLine {
			sb.WriteByte(';')
			line++
			prevCol = 0
			first = true
		}
		if !first {
			sb.WriteByte(',')
		}
		first = false
		vlq(&sb, m.GenCol-prevCol)
		vlq(&sb, m.Source-prevSrc)
		vlq(&sb, m.SrcLine-prevSrcLine)
		vlq(&sb, m.SrcCol-prevSrcCol)
		prevCol, prevSrc, prevSrcLine, prevSrcCol = m.GenCol, m.Source, m.SrcLine, m.SrcCol
	}
	// A module without positions (a package of constants) still has
	// arrays: Vite's dev server reads sources.length.
	sources, contents := b.sources, b.contents
	if sources == nil {
		sources, contents = []string{}, []string{}
	}
	out, _ := json.Marshal(mapJSON{
		Version:        3,
		File:           file,
		Sources:        sources,
		SourcesContent: contents,
		Names:          []string{},
		Mappings:       sb.String(),
	})
	return out
}

// Parse reads the encoded map data, one that JSON returned, back into a
// Builder.
func Parse(data []byte) (*Builder, error) {
	var m mapJSON
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	if len(m.SourcesContent) != len(m.Sources) {
		return nil, fmt.Errorf("source map with %d sources and %d contents", len(m.Sources), len(m.SourcesContent))
	}
	b := NewBuilder()
	for i, s := range m.Sources {
		b.AddSource(s, m.SourcesContent[i])
	}
	line, col, src, srcLine, srcCol := 0, 0, 0, 0, 0
	for s := m.Mappings; s != ""; {
		switch s[0] {
		case ';':
			line++
			col = 0
			s = s[1:]
			continue
		case ',':
			s = s[1:]
			continue
		}
		for _, v := range []*int{&col, &src, &srcLine, &srcCol} {
			d, rest, ok := unvlq(s)
			if !ok {
				return nil, fmt.Errorf("source map with a mapping that does not have four fields")
			}
			*v += d
			s = rest
		}
		b.Add(Mapping{GenLine: line, GenCol: col, Source: src, SrcLine: srcLine, SrcCol: srcCol})
	}
	return b, nil
}

// Shift moves the generated positions down by n lines.
func (b *Builder) Shift(n int) {
	for i := range b.Mappings {
		b.Mappings[i].GenLine += n
	}
}

// Source returns the name and the content of source i.
func (b *Builder) Source(i int) (name, content string) { return b.sources[i], b.contents[i] }

// InlineComment returns a sourceMappingURL comment embedding the map.
func (b *Builder) InlineComment(file string) string {
	return InlineComment(b.JSON(file))
}

// inlinePrefix starts the comment InlineComment returns.
const inlinePrefix = "//# sourceMappingURL=data:application/json;base64,"

// InlineComment returns a sourceMappingURL comment embedding the encoded
// map data.
func InlineComment(data []byte) string {
	return inlinePrefix + base64.StdEncoding.EncodeToString(data) + "\n"
}

// Relocate returns the encoded map data with the absolute paths of its
// sources made relative to dir, the directory of the generated file, with
// forward slashes, as tsc and esbuild write them: the map then works where
// the tree is moved or published, and does not show where it was built.
// A source on another volume stays absolute.
func Relocate(data []byte, dir string) []byte {
	var m mapJSON
	if json.Unmarshal(data, &m) != nil {
		return data
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return data
	}
	changed := false
	for i, s := range m.Sources {
		if !filepath.IsAbs(s) {
			continue
		}
		if rel, err := filepath.Rel(dir, s); err == nil {
			m.Sources[i] = filepath.ToSlash(rel)
			changed = true
		}
	}
	if !changed {
		return data
	}
	out, err := json.Marshal(m)
	if err != nil {
		return data
	}
	return out
}

// ReplaceInline replaces the map that ts embeds at its end (InlineComment)
// with data.
func ReplaceInline(ts string, data []byte) string {
	i := strings.LastIndex(ts, inlinePrefix)
	if i < 0 || strings.Contains(ts[i:len(ts)-1], "\n") {
		return ts
	}
	return ts[:i] + InlineComment(data)
}

// CutInline returns ts without the map embedded at its end (InlineComment).
func CutInline(ts string) string {
	i := strings.LastIndex(ts, inlinePrefix)
	if i < 0 || strings.Contains(ts[i:len(ts)-1], "\n") {
		return ts
	}
	return ts[:i]
}

const b64 = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

func vlq(sb *strings.Builder, v int) {
	u := v << 1
	if v < 0 {
		u = (-v << 1) | 1
	}
	for {
		digit := u & 31
		u >>= 5
		if u > 0 {
			digit |= 32
		}
		sb.WriteByte(b64[digit])
		if u == 0 {
			break
		}
	}
}

// unvlq decodes the number at the start of s and returns the rest.
func unvlq(s string) (v int, rest string, ok bool) {
	for i, shift := 0, 0; i < len(s); i++ {
		d := strings.IndexByte(b64, s[i])
		if d < 0 {
			return 0, s, false
		}
		v |= (d & 31) << shift
		shift += 5
		if d&32 == 0 {
			if v&1 != 0 {
				return -(v >> 1), s[i+1:], true
			}
			return v >> 1, s[i+1:], true
		}
	}
	return 0, s, false
}
