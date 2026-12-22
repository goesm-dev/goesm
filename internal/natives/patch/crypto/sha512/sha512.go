//go:build goesm

// goesm's patch of package crypto/sha512: the runtime (runtime/src/hash.ts)
// hashes in Sum512 and the others, without a state.
package sha512

// once512 and the others store the sum of data in out.
func once512(data []byte, out *[Size]byte)
func once384(data []byte, out *[Size384]byte)
func once512_224(data []byte, out *[Size224]byte)
func once512_256(data []byte, out *[Size256]byte)

// Sum512 returns the SHA512 checksum of the data.
func Sum512(data []byte) (sum [Size]byte) {
	once512(data, &sum)
	return
}

// Sum384 returns the SHA384 checksum of the data.
func Sum384(data []byte) (sum [Size384]byte) {
	once384(data, &sum)
	return
}

// Sum512_224 returns the Sum512/224 checksum of the data.
func Sum512_224(data []byte) (sum [Size224]byte) {
	once512_224(data, &sum)
	return
}

// Sum512_256 returns the Sum512/256 checksum of the data.
func Sum512_256(data []byte) (sum [Size256]byte) {
	once512_256(data, &sum)
	return
}
