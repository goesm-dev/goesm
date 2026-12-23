package lower

import (
	"fmt"
	"slices"
	"testing"
)

// TestLazyTypes checks that lazyTypes writes the constants of the types
// that other code uses as values and the others as functions, which their
// uses call, and moves the source positions after them.
func TestLazyTypes(t *testing.T) {
	pe := &pkgEmitter{tab: &posTable{}, eagerTypes: map[string]bool{"$t2": true}}
	w := newWriter(pe.tab)
	w.ln("const é = 1;")
	w.ln("%sconst $t1 = \x03$rt.funcOf([], [], false)\x04;", pe.tab.mark(1))
	w.ln("const $t2 = \x03$rt.funcOf([$t1\x02, %sx], [$rt.sliceOf($t1\x02)], false)\x04; // é%s.", pe.tab.mark(2), pe.tab.mark(3))
	w.indent++
	w.ln("f($t2\x02, $t1\x02, \"é\", %s$t1\x02); %sg();", pe.tab.mark(4), pe.tab.mark(5))
	w.indent--
	w.ln("%sconst z = 0;", pe.tab.mark(6))
	line, col := w.line, w.col
	pe.lazyTypes(w)
	const want = `const é = 1;
const $t1 = () => $rt.funcOf([], [], false);
const $t2 = /* @__PURE__ */ (() => $rt.funcOf([$t1(), x], [$rt.sliceOf($t1())], false))(); // é.
  f($t2, $t1(), "é", $t1()); g();
const z = 0;
`
	if got := w.String(); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if w.line != line || w.col != col {
		t.Errorf("ends at %d:%d, want %d:%d", w.line, w.col, line, col)
	}
	var at []string
	for _, m := range w.maps {
		at = append(at, fmt.Sprintf("%d %d:%d", m.pos, m.line, m.col))
	}
	if want := []string{"1 1:0", "2 2:54", "3 2:95", "4 3:21", "5 3:29", "6 4:0"}; !slices.Equal(at, want) {
		t.Errorf("positions are %v, want %v", at, want)
	}
}
