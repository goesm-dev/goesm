// Command inflate decompresses streams, whole, cut off and changed, from
// readers that have their input in memory and one that does not, and prints
// checksums of what it reads.
package main

import (
	"bufio"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"errors"
	"fmt"
	"hash/adler32"
	"hash/crc32"
	"io"
	"strings"
)

// rng is a linear congruential generator.
type rng uint32

func (r *rng) next(n int) int {
	*r = *r*1664525 + 1013904223
	return int(*r>>8) % n
}

// messages returns data that compresses to literals, to matches of all
// lengths and distances, and not at all.
func messages() map[string][]byte {
	r := rng(1)
	m := map[string][]byte{
		"empty": nil,
		"one":   {'a'},
		"zeros": make([]byte, 70000),
	}
	var text strings.Builder
	words := strings.Fields("the quick brown fox jumps over a lazy dog and then another one, 1234567890 times; Go's gzip")
	for text.Len() < 70000 {
		text.WriteString(words[r.next(len(words))])
		text.WriteByte(" \n"[r.next(20)/19])
	}
	m["text"] = []byte(text.String())
	m["short"] = m["text"][:150]
	random := make([]byte, 40000)
	for i := range random {
		random[i] = byte(r.next(256))
	}
	m["random"] = random
	skewed := make([]byte, 50000)
	for i := range skewed {
		// Some symbols are so rare that their codes have more than 9 bits.
		x := r.next(1 << 16)
		for x > 0 && skewed[i] < 200 {
			x >>= 1
			skewed[i]++
		}
		if r.next(500) == 0 {
			skewed[i] = byte(r.next(256))
		}
	}
	m["skewed"] = skewed
	// Copies from near and from far, up to the whole window.
	far := bytes.Clone(random[:33000])
	for len(far) < 150000 {
		d := 1 + r.next(32768)
		if r.next(3) == 0 {
			d = 1 + r.next(40)
		}
		for range 3 + r.next(300) {
			far = append(far, far[len(far)-d])
		}
	}
	m["far"] = far
	return m
}

// slow hides that its reader has its input in memory.
type slow struct{ *bytes.Reader }

var readers = []struct {
	name string
	new  func(b []byte) io.Reader
}{
	{"slow", func(b []byte) io.Reader { return slow{bytes.NewReader(b)} }},
	{"bytes", func(b []byte) io.Reader { return bytes.NewReader(b) }},
	{"buffer", func(b []byte) io.Reader { return bytes.NewBuffer(b) }},
	{"strings", func(b []byte) io.Reader { return strings.NewReader(string(b)) }},
	{"bufio", func(b []byte) io.Reader { return bufio.NewReader(slow{bytes.NewReader(b)}) }},
	{"small bufio", func(b []byte) io.Reader { return bufio.NewReaderSize(slow{bytes.NewReader(b)}, 16) }},
	{"plain", func(b []byte) io.Reader { return struct{ io.Reader }{bytes.NewReader(b)} }},
}

// read reads all of z with buffers of size bytes and returns the checksum of
// the bytes and of how many each call read, and the error.
func read(z io.Reader, size int) string {
	b := make([]byte, size)
	c, calls, total := crc32.NewIEEE(), uint32(0), 0
	for {
		n, err := z.Read(b)
		c.Write(b[:n])
		total += n
		calls = calls*31 + uint32(n)
		if err != nil {
			var corrupt flate.CorruptInputError
			return fmt.Sprintf("%d %08x %08x %v %t", total, c.Sum32(), calls, err, errors.As(err, &corrupt))
		}
	}
}

// rest describes what the inflater left in r.
func rest(r io.Reader) string {
	var last byte
	var err error
	if u, ok := r.(io.ByteScanner); ok {
		if err = u.UnreadByte(); err == nil {
			last, _ = u.ReadByte()
		}
	}
	b, _ := io.ReadAll(r)
	return fmt.Sprintf("%q %d %v", b, last, err)
}

func whole(m map[string][]byte) {
	for _, name := range []string{"empty", "one", "zeros", "text", "short", "random", "skewed", "far"} {
		for _, level := range []int{flate.HuffmanOnly, 0, 1, 6, 9} {
			var out bytes.Buffer
			w, _ := flate.NewWriter(&out, level)
			w.Write(m[name][:len(m[name])/2])
			w.Flush()
			w.Write(m[name][len(m[name])/2:])
			w.Close()
			out.WriteString("rest")
			for _, r := range readers {
				for _, size := range []int{1 << 16, 1000} {
					in := r.new(out.Bytes())
					fmt.Println(name, level, r.name, size, read(flate.NewReader(in), size), rest(in))
				}
			}
		}
	}
}

// damaged reads streams that are cut off or in which a byte is changed.
func damaged(m map[string][]byte) {
	for _, name := range []string{"short", "skewed", "far"} {
		for _, level := range []int{flate.HuffmanOnly, 6} {
			var out bytes.Buffer
			w, _ := flate.NewWriter(&out, level)
			w.Write(m[name][:min(len(m[name]), 34000)])
			w.Close()
			b := out.Bytes()
			for i, r := range readers {
				x := rng(7)
				results := crc32.NewIEEE()
				for range 60 {
					n := x.next(len(b))
					in := r.new(b[:n])
					fmt.Fprintln(results, n, read(flate.NewReader(in), 4096), rest(in))
					c := bytes.Clone(b)
					n = x.next(min(len(c), []int{100, len(c)}[x.next(2)]))
					c[n] ^= 1 << x.next(8)
					in = r.new(c)
					s := read(flate.NewReader(in), 4096)
					fmt.Fprintln(results, n, s, rest(in))
					if i == 0 {
						fmt.Println(n, s)
					}
				}
				fmt.Printf("%s %d %s %08x\n", name, level, r.name, results.Sum32())
			}
		}
	}
	// A block with fixed codes that refers to data before the start, one with
	// a reserved length, one with a reserved distance, and one of a reserved
	// type.
	for _, b := range []string{"\x4b\x04\x12", "\x1b\x03\x00\x00", "\x4b\x4c\x84\x0f", "\x07", "\x63\x18\x03", ""} {
		for _, r := range readers {
			fmt.Printf("%x %s %s\n", b, r.name, read(flate.NewReader(r.new([]byte(b))), 100))
		}
	}
}

func formats(m map[string][]byte) {
	text := m["text"]
	var out bytes.Buffer
	g := gzip.NewWriter(&out)
	g.Name = "name"
	g.Comment = "a comment"
	g.Extra = []byte("extra")
	g.Write(text)
	g.Close()
	g.Reset(&out)
	g.Write(text[:500])
	g.Close()
	for _, r := range readers {
		z, err := gzip.NewReader(r.new(out.Bytes()))
		fmt.Println(z.Name, z.Comment, string(z.Extra), err, read(z, 5000))
	}
	b := bytes.Clone(out.Bytes())
	b[len(b)-6]++
	z, _ := gzip.NewReader(bytes.NewReader(b))
	fmt.Println(read(z, 5000))

	dict := text[:40000]
	out.Reset()
	w, _ := zlib.NewWriterLevelDict(&out, 9, dict)
	w.Write(text)
	w.Close()
	for _, r := range readers {
		z, err := zlib.NewReaderDict(r.new(out.Bytes()), dict)
		if err != nil {
			fmt.Println(err)
			continue
		}
		fmt.Println(read(z, 5000))
		// The reader can be used again, with other tables and no dictionary.
		var again bytes.Buffer
		w := zlib.NewWriter(&again)
		w.Write(m["skewed"])
		w.Close()
		fmt.Println(z.(zlib.Resetter).Reset(r.new(again.Bytes()), nil), read(z, 5000))
	}
}

func checksums(m map[string][]byte) {
	tables := []*crc32.Table{crc32.IEEETable, crc32.MakeTable(crc32.Castagnoli), crc32.MakeTable(crc32.Koopman)}
	array := [40]byte(m["random"][:40])
	ones := bytes.Repeat([]byte{0xff}, 20000)
	for _, t := range tables {
		for n := range 40 {
			fmt.Printf("%08x %08x ", crc32.Checksum(m["random"][n:2*n+1], t), crc32.Checksum(array[n/2:n], t))
		}
		c := crc32.New(t)
		for i, n := 0, 0; n < 30000; i++ {
			c.Write(m["far"][n : n+i])
			n += i
		}
		fmt.Printf("\n%08x %08x %08x\n", c.Sum32(), crc32.Checksum(ones, t), crc32.Update(0xfffffffe, t, ones))
	}
	fmt.Printf("%08x %08x\n", crc32.ChecksumIEEE(nil), crc32.ChecksumIEEE(m["text"]))
	for n := range 40 {
		fmt.Printf("%08x %08x ", adler32.Checksum(m["random"][n:2*n+1]), adler32.Checksum(array[n/2:n]))
	}
	a := adler32.New()
	for i, n := 0, 0; n < 30000; i++ {
		a.Write(m["far"][n : n+i])
		n += i
	}
	fmt.Printf("\n%08x", a.Sum32())
	for range 5 {
		a.Write(ones)
		fmt.Printf(" %08x", a.Sum32())
	}
	fmt.Println()
}

func main() {
	m := messages()
	whole(m)
	damaged(m)
	formats(m)
	checksums(m)
}
