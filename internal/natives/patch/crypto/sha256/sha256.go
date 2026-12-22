//go:build goesm

// goesm's patch of package crypto/sha256: Sum256 and Sum224 ask the host's
// SHA-2 where there is one.
package sha256

// once256 and once224 store the sum of data the host computes, if it
// has the hash function.
func once256(data []byte, out *[Size]byte) bool
func once224(data []byte, out *[Size224]byte) bool

// Sum256 returns the SHA256 checksum of the data.
func Sum256(data []byte) (sum [Size]byte) {
	if !once256(data, &sum) {
		h := New()
		h.Write(data)
		h.Sum(sum[:0])
	}
	return
}

// Sum224 returns the SHA224 checksum of the data.
func Sum224(data []byte) (sum [Size224]byte) {
	if !once224(data, &sum) {
		h := New224()
		h.Write(data)
		h.Sum(sum[:0])
	}
	return
}
