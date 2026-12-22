package test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/goesm-dev/goesm/internal/build"
)

// TestBundleSize builds small libraries minified and checks that the bundle
// keeps only what they use: package variables with side-effect-free
// initializers (unicode's tables) and defined types with their methods are
// declared with pure expressions, which the bundler drops when unused, method
// tables list only the methods that can be called dynamically, with the
// functions only of those reachable code calls, and the runtime is imported
// only by name.
func TestBundleSize(t *testing.T) {
	for _, c := range []struct {
		pkg string
		max int // bytes
	}{
		{"./add", 12_000}, // 71 KB when entry modules re-exported the whole runtime as $runtime
		// 363 KB when unicode's tables and every type were kept, 29 KB
		// with CaseRanges, which the engine's case mapping does without.
		{"./upper", 20_000},
		// 71 KB with unicode's tables of categories and cases, which the
		// engine's character classes and case mapping do without.
		{"./words", 28_000},
		// 133 KB; 36 KB with slices' pdqsortOrdered, which sort.Ints of
		// a []int does without.
		{"./sorted", 28_000},
		// 158 KB when method tables listed every method and package
		// variables kept their initializers (internal/cpu, syscall/js).
		{"./timeonly", 48_000},
		// 568 KB when the method tables kept example.com/tree's Dump,
		// which only Dump calls, with fmt, and with unicode's category
		// and script tables, which regexp/syntax needs only for \p; 223
		// KB with regexp's parser and engines, which a pattern known at
		// compile time and translated to a RegExp does not need.
		{"./regex", 60_000},
		// A pattern regexp's engines match, without the tables. Its
		// earlier pattern, (\w+)@(\w+), became a RegExp and the case
		// stopped testing the engines.
		{"./regexgo", 160_000},
		// 35 KB when the runtime's printing of panic values kept every
		// Error method, NumError's with strconv.Quote and its tables.
		{"./atoi", 20_000},
		// 210 KB with regexp's parser and engines.
		{"./datere", 40_000},
		// 215 KB when the initializers of an imported package's
		// variables compiling constant patterns ran though nothing used
		// the variables, keeping regexp with its parser and engines.
		{"./unusedre", 16_000},
		// 2.6 MB with the Transport's own connections (TLS, HTTP/2,
		// X.509), which a program giving no Transport a dialer of its own
		// does not use, as it sends its requests with fetch; 979 KB with
		// the Transport's dialing of connections for its idle pool and its
		// Proxy, ProxyFromEnvironment, which only dialing calls, with
		// their async callers; 564 KB when reflection could get any value
		// stored in an interface value, as the Transport is in a
		// RoundTripper, with the certificates of its TLS configuration and
		// their big.Ints, which fmt prints with a method; 425 KB with
		// GODEBUG's bisect matcher and os.File, for the logger.
		{"./httpget", 400_000},
		// 553 KB with encoding/json, json v2 and jsontext, which the
		// runtime's decoder does without.
		{"./jsondecode", 45_000},
		// 228 KB when json.Compact and json.Indent formatted with json v2's
		// encoder, in package jsontext.
		{"./jsonindent", 60_000},
		// 162 KB when log's standard logger and Fprintf(os.Stderr, ...)
		// wrote through os.File, with internal/poll and syscall.
		{"./logs", 130_000},
		// 28 KB when the initializers of encoding/json, reflect and
		// net/netip (unique.Make), internal/godebug and syscall (the
		// host's fs) ran in a program that imports them through another
		// package and uses none of what they set up.
		{"./unusedinit", 12_000},
		// 121 KB when the methods of every type its packages convert to
		// an interface type were kept, Dump with fmt, though only values
		// of type any, which hold no *item, reach JavaScript.
		{"./ifacehandle", 32_000},
		// 390 KB when importing net/http for its constants ran the
		// initializers of the host's feature checks (syscall/js reads),
		// GODEBUG settings, the server's registration with the host,
		// crypto/x509's anyPolicyOID (fmt for a panic) and os.Stdin
		// (a case of runtime.GOOS for the BSDs), and when every
		// //go:linkname provider was kept, net/textproto's
		// readMIMEHeader with fmt; 112 KB with log's std and godebug.
		{"./httpstatus", 14_000},
		// 305 KB when calls of a function parameter, making a time zone or a
		// time, the errors of strconv and net/url and unlocking a mutex were
		// effects, and when every other round of the analysis took the
		// functions that only an unused initializer calls as blocking again
		// (log's std).
		{"./unusedvars", 18_000},
	} {
		t.Run(c.pkg[2:], func(t *testing.T) {
			out := t.TempDir()
			res, err := build.Build(build.Options{Dir: testdata("bundlesize"), Patterns: []string{c.pkg}, OutDir: out, Minify: true})
			if err != nil {
				t.Fatal(err)
			}
			for _, o := range res.Outputs {
				if fi, err := os.Stat(o); err == nil && filepath.Ext(o) == ".js" {
					t.Logf("%s: %d bytes", c.pkg, fi.Size())
					if fi.Size() > int64(c.max) {
						t.Errorf("%s: bundle is %d bytes, more than %d", c.pkg, fi.Size(), c.max)
					}
					return
				}
			}
			t.Fatal("no JS output")
		})
	}
}
