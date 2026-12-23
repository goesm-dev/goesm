//go:build goesm

// goesm's patch of package compress/flate: the runtime (runtime/src/flate.ts)
// decodes the symbols of Huffman blocks from what the input has in memory.
package flate

import (
	"bufio"
	"bytes"
	"io"
	"math/bits"
	"strings"
)

// inflate decodes symbols of the current block from in, which has the next
// bytes of the input, and returns how many it took. It leaves the end of the
// block, errors, and what needs more input or room in f.dict to huffmanBlock.
func inflate(f *decompressor, in []byte) int

// huffmanInit is huffmanDecoder.init without its checks of itself.
func huffmanInit(h *huffmanDecoder, lengths []int) bool

func (h *huffmanDecoder) init(lengths []int) bool { return huffmanInit(h, lengths) }

// inflateBufio calls inflate with the bytes that r has in memory, takes those
// that inflate did from r, and returns how many.
func inflateBufio(f *decompressor, r *bufio.Reader) int

// rest returns the last n bytes that r reads, without copying them, and
// restString some of the first of them.
func rest(r *bytes.Reader, n int) []byte
func restString(r *strings.Reader, n int) []byte

// inflateBuffered calls inflate with the bytes that f.r has in memory, if
// any, and takes those that inflate did from f.r.
func (f *decompressor) inflateBuffered() {
	n := 0
	switch r := f.r.(type) {
	case *bufio.Reader:
		n = inflateBufio(f, r)
	case *bytes.Reader:
		n = inflate(f, rest(r, r.Len()))
		r.Seek(int64(n), io.SeekCurrent)
	case *bytes.Buffer:
		if n = inflate(f, r.Bytes()); n > 0 {
			r.Next(n)
		}
	case *strings.Reader:
		n = inflate(f, restString(r, r.Len()))
		r.Seek(int64(n), io.SeekCurrent)
	}
	f.roffset += int64(n)
}

// Decode a single Huffman block from f.
// hl and hd are the Huffman states for the lit/length values
// and the distance values, respectively. If hd == nil, using the
// fixed distance encoding associated with fixed Huffman blocks.
func (f *decompressor) huffmanBlock() {
	const (
		stateInit = iota // Zero value must be stateInit
		stateDict
	)

	switch f.stepState {
	case stateInit:
		goto readLiteral
	case stateDict:
		goto copyHistory
	}

readLiteral:
	// Read literal and/or (length, distance) according to RFC section 3.2.3.
	{
		f.inflateBuffered()
		if f.dict.availWrite() == 0 {
			f.toRead = f.dict.readFlush()
			f.step = (*decompressor).huffmanBlock
			f.stepState = stateInit
			return
		}
		v, err := f.huffSym(f.hl)
		if err != nil {
			f.err = err
			return
		}
		var n uint // number of bits extra
		var length int
		switch {
		case v < 256:
			f.dict.writeByte(byte(v))
			if f.dict.availWrite() == 0 {
				f.toRead = f.dict.readFlush()
				f.step = (*decompressor).huffmanBlock
				f.stepState = stateInit
				return
			}
			goto readLiteral
		case v == 256:
			f.finishBlock()
			return
		// otherwise, reference to older data
		case v < 265:
			length = v - (257 - 3)
			n = 0
		case v < 269:
			length = v*2 - (265*2 - 11)
			n = 1
		case v < 273:
			length = v*4 - (269*4 - 19)
			n = 2
		case v < 277:
			length = v*8 - (273*8 - 35)
			n = 3
		case v < 281:
			length = v*16 - (277*16 - 67)
			n = 4
		case v < 285:
			length = v*32 - (281*32 - 131)
			n = 5
		case v < maxNumLit:
			length = 258
			n = 0
		default:
			f.err = CorruptInputError(f.roffset)
			return
		}
		if n > 0 {
			for f.nb < n {
				if err = f.moreBits(); err != nil {
					f.err = err
					return
				}
			}
			length += int(f.b & uint32(1<<n-1))
			f.b >>= n
			f.nb -= n
		}

		var dist int
		if f.hd == nil {
			for f.nb < 5 {
				if err = f.moreBits(); err != nil {
					f.err = err
					return
				}
			}
			dist = int(bits.Reverse8(uint8(f.b & 0x1F << 3)))
			f.b >>= 5
			f.nb -= 5
		} else {
			if dist, err = f.huffSym(f.hd); err != nil {
				f.err = err
				return
			}
		}

		switch {
		case dist < 4:
			dist++
		case dist < maxNumDist:
			nb := uint(dist-2) >> 1
			// have 1 bit in bottom of dist, need nb more.
			extra := (dist & 1) << nb
			for f.nb < nb {
				if err = f.moreBits(); err != nil {
					f.err = err
					return
				}
			}
			extra |= int(f.b & uint32(1<<nb-1))
			f.b >>= nb
			f.nb -= nb
			dist = 1<<(nb+1) + 1 + extra
		default:
			f.err = CorruptInputError(f.roffset)
			return
		}

		// No check on length; encoding can be prescient.
		if dist > f.dict.histSize() {
			f.err = CorruptInputError(f.roffset)
			return
		}

		f.copyLen, f.copyDist = length, dist
		goto copyHistory
	}

copyHistory:
	// Perform a backwards copy according to RFC section 3.2.3.
	{
		cnt := f.dict.tryWriteCopy(f.copyDist, f.copyLen)
		if cnt == 0 {
			cnt = f.dict.writeCopy(f.copyDist, f.copyLen)
		}
		f.copyLen -= cnt

		if f.dict.availWrite() == 0 || f.copyLen > 0 {
			f.toRead = f.dict.readFlush()
			f.step = (*decompressor).huffmanBlock // We need to continue this work
			f.stepState = stateDict
			return
		}
		goto readLiteral
	}
}
