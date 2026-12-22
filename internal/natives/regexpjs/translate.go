package regexpjs

import "regexp/syntax"

// Translate returns the source of the RegExp that matches as the pattern
// parsed as re does, and its kind for the runtime (rxEmpty and rxBytes in
// regexpjs.go), or ok == false if a program must match it with Go's engine.
func Translate(re *syntax.Regexp) (src string, kind int, ok bool) {
	src, kind, _, ok = rxTranslate(re, 2000, 1<<22)
	return src, kind, ok
}
