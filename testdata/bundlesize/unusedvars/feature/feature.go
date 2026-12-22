// Package feature has package-level variables of the kinds that programs
// declare, and a function that uses none of them.
package feature

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

var (
	images = []string{"image/png", "image/jpeg"}
	sizes  = map[string]int{"small": 1, "large": 2}

	// Time zones and times.
	Tokyo = time.FixedZone("Asia/Tokyo", 9*60*60)
	Epoch = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	Start = must(time.Parse(time.RFC3339, "2020-01-01T00:00:00Z"))

	// Copies of slices and maps, and their keys and values.
	Accept    = append(images, "image/webp")
	All       = slices.Concat(images, []string{"image/gif"})
	Header    = strings.Join(slices.Concat(images, []string{"image/webp"}), ",")
	Sizes     = maps.Clone(sizes)
	SizeNames = slices.Sorted(maps.Keys(sizes))
	Numbers   = slices.Collect(maps.Values(sizes))
	Ordered   = func() []string { s := slices.Clone(images); slices.Sort(s); return s }()
	ByName    = func() []string {
		s := slices.Clone(images)
		slices.SortFunc(s, func(a, b string) int { return cmp.Compare(len(a), len(b)) })
		return s
	}()

	// Strings made by functions that call a function for each rune.
	Title   = strings.ToUpper("title")
	Words   = strings.Fields("a b c")
	Letters = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) {
			return r
		}
		return -1
	}, "a1b2")

	// Formatted strings and errors, and parsed numbers and addresses.
	ErrSize  = errors.New("size")
	ErrLarge = fmt.Errorf("too large: %w", ErrSize)
	Version  = fmt.Sprintf("v%d.%s", 1, "2")
	Limit    = must(strconv.Atoi("12"))
	Ratio    = must(strconv.ParseFloat("0.5", 64))
	Base     = must(url.Parse("https://example.com/a"))
	Private  = netip.MustParsePrefix("10.0.0.0/8")

	Logger = log.New(os.Stderr, "feature: ", 0)
	Mux    = http.NewServeMux()
)

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// Label makes a label of n stars.
func Label(n int) string { return "label " + strings.Repeat("*", n) }
