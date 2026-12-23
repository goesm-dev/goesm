//go:build goesm

package flate

import (
	"fmt"
	"io"
	"slices"
)

// deflater is the compressor of a Writer, which the runtime has
// (runtime/src/deflate.ts).
type deflater struct{}

func newDeflater(level int) *deflater

// deflate takes bytes of p until there is output, and returns how many, and
// deflateFlush compresses all that it took.
func deflate(d *deflater, p []byte) int
func deflateFlush(d *deflater, end bool)

// deflateOutput returns the output that the next call of the io.Writer gets,
// or nil.
func deflateOutput(d *deflater) []byte

func deflateReset(d *deflater, dict []byte)
func deflateDict(d *deflater, dict []byte)

// A Writer takes data written to it and writes the compressed
// form of that data to an underlying writer (see [NewWriter]).
type Writer struct {
	st   *deflater
	w    io.Writer
	err  error
	dict []byte
	*unused
}

// unused has the field of what this patch replaces, which still has to
// compile.
type unused struct{ d compressor }

func NewWriter(w io.Writer, level int) (*Writer, error) {
	if level < HuffmanOnly || level > BestCompression {
		return nil, fmt.Errorf("flate: invalid compression level %d: want value in range [-2, 9]", level)
	}
	if level == DefaultCompression {
		level = 6
	}
	return &Writer{st: newDeflater(level), w: w}, nil
}

func NewWriterDict(w io.Writer, level int, dict []byte) (*Writer, error) {
	zw, err := NewWriter(w, level)
	if err != nil {
		return nil, err
	}
	deflateDict(zw.st, dict)
	// Clone dict so we can Reset without changing the provided slice.
	zw.dict = slices.Clone(dict)
	return zw, err
}

// write writes the output of d.
func (w *Writer) write() {
	for b := deflateOutput(w.st); b != nil; b = deflateOutput(w.st) {
		if _, w.err = w.w.Write(b); w.err != nil {
			return
		}
	}
}

func (w *Writer) Write(data []byte) (n int, err error) {
	if w.err != nil {
		return 0, w.err
	}
	n = len(data)
	for len(data) > 0 {
		data = data[deflate(w.st, data):]
		if w.write(); w.err != nil {
			return 0, w.err
		}
	}
	return n, nil
}

func (w *Writer) Flush() error {
	if w.err != nil {
		return w.err
	}
	deflateFlush(w.st, false)
	w.write()
	return w.err
}

func (w *Writer) Close() error {
	if w.err == errWriterClosed {
		return nil
	}
	if w.err != nil {
		return w.err
	}
	deflateFlush(w.st, true)
	if w.write(); w.err != nil {
		return w.err
	}
	w.err = errWriterClosed
	w.w = nil
	return nil
}

func (w *Writer) Reset(dst io.Writer) {
	w.w = dst
	w.err = nil
	deflateReset(w.st, w.dict)
}
