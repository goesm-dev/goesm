//go:build goesm

// goesm's patch of package crypto/sha512: Sum512 and the others ask the
// host's SHA-2 where there is one.
package sha512

// once512 and the others store the sum of data the host computes, if it
// has the hash function.
func once512(data []byte, out *[Size]byte) bool
func once384(data []byte, out *[Size384]byte) bool
func once512_224(data []byte, out *[Size224]byte) bool
func once512_256(data []byte, out *[Size256]byte) bool

// Sum512 returns the SHA512 checksum of the data.
func Sum512(data []byte) (sum [Size]byte) {
	if !once512(data, &sum) {
		h := New()
		h.Write(data)
		h.Sum(sum[:0])
	}
	return
}

// Sum384 returns the SHA384 checksum of the data.
func Sum384(data []byte) (sum [Size384]byte) {
	if !once384(data, &sum) {
		h := New384()
		h.Write(data)
		h.Sum(sum[:0])
	}
	return
}

// Sum512_224 returns the Sum512/224 checksum of the data.
func Sum512_224(data []byte) (sum [Size224]byte) {
	if !once512_224(data, &sum) {
		h := New512_224()
		h.Write(data)
		h.Sum(sum[:0])
	}
	return
}

// Sum512_256 returns the Sum512/256 checksum of the data.
func Sum512_256(data []byte) (sum [Size256]byte) {
	if !once512_256(data, &sum) {
		h := New512_256()
		h.Write(data)
		h.Sum(sum[:0])
	}
	return
}
