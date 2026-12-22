//go:build goesm

// goesm's patch of package crypto/sha256: the runtime (runtime/src/hash.ts)
// hashes in Sum256 and Sum224, without a state.
package sha256

// once256 and once224 store the sum of data in out.
func once256(data []byte, out *[Size]byte)
func once224(data []byte, out *[Size224]byte)

// Sum256 returns the SHA256 checksum of the data.
func Sum256(data []byte) (sum [Size]byte) {
	once256(data, &sum)
	return
}

// Sum224 returns the SHA224 checksum of the data.
func Sum224(data []byte) (sum [Size224]byte) {
	once224(data, &sum)
	return
}
