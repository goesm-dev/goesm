//go:build goesm

// goesm's patch of package crypto/internal/fips140/pbkdf2: the runtime
// derives the key where it has the hash function, with the host's PBKDF2 if
// there is one.
package pbkdf2

// derive stores the key derived with the hash function of h, whose hashes
// have size bytes, in dk, and reports whether the runtime has the hash
// function. len(dk) is a multiple of size.
func derive(h hash.Hash, password string, salt []byte, iter, size int, dk []byte) bool

//goesm:original keyOf
func Key[Hash hash.Hash](h func() Hash, password string, salt []byte, iter, keyLength int) ([]byte, error) {
	if keyLength > 0 {
		d := h()
		size := d.Size()
		if numBlocks := divRoundUp(keyLength, size); numBlocks < 1<<32 {
			dk := make([]byte, numBlocks*size)
			if derive(d, password, salt, iter, size, dk) {
				setServiceIndicator(salt, keyLength)
				return dk[:keyLength], nil
			}
		}
	}
	return keyOf(h, password, salt, iter, keyLength)
}
