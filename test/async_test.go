package test

import (
	"os"
	"regexp"
	"testing"
)

// TestAsyncStaysLocal checks that functions that cannot block are lowered
// as synchronous although the program uses iter.Pull and calls of
// interfaces and function values some of whose implementations block, or
// calls functions that block only for some arguments: an async function
// makes its callers async and each call cost a turn of the event loop.
func TestAsyncStaysLocal(t *testing.T) {
	for _, c := range []struct {
		program   string
		async     []string            // functions of the main package
		sync      []string            // functions of the main package
		syncStd   map[string][]string // package path → functions
		awaitOnly string              // a conditional await of the program
	}{
		{
			program: "iterpullcalls",
			async:   []string{"sum", "firstTwo", "closure", "pairs", "main"},
			syncStd: map[string][]string{
				"strings": {"ToUpper", "IndexFunc"},
				"fmt":     {"Sprint", "Sprintf"},
				"os":      {"Getenv"},
				"slices":  {"SortFunc"},
				"reflect": {"rtype$FieldByNameFunc"},
			},
		},
		{
			program:   "asynccalls",
			async:     []string{"fill", "apply"},
			awaitOnly: `instanceof Promise \? await`,
		},
		{
			program: "funcvars",
			async:   []string{"relay", "waitOne", "main"},
			sync:    []string{"add", "handle"},
		},
		{
			program: "funcfields",
			async:   []string{"area", "main"},
			sync:    []string{"cache$get", "render", "each", "twice", "count", "note", "join"},
			syncStd: map[string][]string{"sync": {"Pool$Get"}},
		},
		{
			// One blocking io.Reader, func(string) string and func() keep
			// the code that cannot reach them synchronous.
			program: "asyncprecise",
			async:   []string{"chanReader$Read", "drain", "source$next", "handle", "shout", "main"},
			sync:    []string{"randomLen", "quote", "applyAll", "env", "setup", "once", "pooled", "lengths"},
			syncStd: map[string][]string{
				"crypto/rand":   {"Read"},
				"encoding/json": {"Encoder$Encode"},
				"os":            {"Getenv"},
				"sync":          {"Pool$Get"},
				// Only code that never runs passes Each a function that waits.
				"programs/asyncprecise/walk": {"Each"},
			},
		},
		{
			// The channel operations of a select with a default case
			// never wait, nor do time.Timer's Stop and Reset.
			program: "selectnowait",
			async:   []string{"main"},
			sync:    []string{"drain", "trySend", "isClosed", "stopTimer", "resetTimer", "cancelAfter"},
			syncStd: map[string][]string{"time": {"Timer$Stop", "Timer$Reset", "AfterFunc", "NewTimer"}},
		},
		{
			program: "methodvalues",
			async:   []string{"waiter$wait", "slow$call", "viaIface", "main"},
			sync:    []string{"move", "bump", "counter$add", "counter$get"},
		},
		{
			program: "paramsync",
			async:   []string{"apply", "twice", "write", "main"},
			sync:    []string{"label", "count", "digest", "build", "apply$sync", "twice$sync", "write$sync"},
			syncStd: map[string][]string{"fmt": {"Sprintf", "Fprintf$sync"}},
		},
		{
			// A timer's function, an exported field no reflection reaches,
			// one of two results and the function a call returns wait
			// only where they are called.
			program: "callbacks",
			async:   []string{"task$start", "slow", "delay", "run", "fire", "last", "main"},
			sync:    []string{"cleanup", "quick", "title", "words"},
			syncStd: map[string][]string{"time": {"AfterFunc"}, "strings": {"FieldsSeq"}},
		},
		{
			// What a function returns waits only where it was passed
			// something that does.
			program: "closures",
			async:   []string{"first", "connect", "fetch", "forward", "pong", "slowly", "slowHead", "later", "main"},
			sync: []string{"sum", "prepare", "settings", "serve", "area", "double", "head", "cached",
				"both", "logged$sync", "lazy$sync", "counter$count$sync"},
			syncStd: map[string][]string{"sync": {"OnceValue$sync", "Once$Do$sync"}},
		},
		{
			// Go's engines read a RuneReader through their input
			// interface: only the methods that take one may wait.
			program: "regexpwait",
			async:   []string{"waiting$ReadRune", "readers", "main"},
			sync:    []string{"text", "longInput"},
			syncStd: map[string][]string{"regexp": {
				"MustCompile", "Regexp$MatchString", "Regexp$Match", "Regexp$FindAllString", "Regexp$FindStringSubmatch",
				"Regexp$FindStringSubmatchIndex", "Regexp$FindAllIndex", "Regexp$ReplaceAllString", "Regexp$Split",
				"Regexp$findIn", "machine$match$sync", "Regexp$onePassIn", "Regexp$backtrackIn",
			}},
		},
	} {
		t.Run(c.program, func(t *testing.T) {
			bundle := buildPkg(t, testdata("programs"), "./"+c.program)
			read := func(pkgPath string) string {
				b, err := os.ReadFile(tsEntry(t, bundle, pkgPath))
				if err != nil {
					t.Fatal(err)
				}
				return string(b)
			}
			check := func(ts, pkg string, names []string, async bool) {
				for _, n := range names {
					re := regexp.MustCompile(`(?m)^(async )?function ` + regexp.QuoteMeta(n) + `(?:<[^>]*>)?\(`)
					m := re.FindStringSubmatch(ts)
					switch {
					case m == nil:
						t.Errorf("%s.%s not found", pkg, n)
					case (m[1] != "") != async:
						t.Errorf("%s.%s: async is %v, want %v", pkg, n, m[1] != "", async)
					}
				}
			}
			main := read("programs/" + c.program)
			check(main, "main", c.async, true)
			check(main, "main", c.sync, false)
			for pkg, names := range c.syncStd {
				check(read(pkg), pkg, names, false)
			}
			if c.awaitOnly != "" && !regexp.MustCompile(c.awaitOnly).MatchString(main) {
				t.Errorf("no conditional await in %s", c.program)
			}
		})
	}
}
