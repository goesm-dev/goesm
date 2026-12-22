//go:build goesm

// goesm's patch of package crypto/internal/fips140/aes: the runtime
// (runtime/src/aes.ts) encrypts and decrypts whole messages, with the host's
// ciphers where there are any and on int32 values elsewhere.
package aes

// A Key is an AESKey of the runtime.
type Key struct{}

// KeyOf returns the key of b.
func KeyOf(b *Block) *Key { return b.key }

func newKey(key []byte) *Key
func encrypt(k *Key, dst, src []byte)
func decrypt(k *Key, dst, src []byte)

func newBlock(c *Block, key []byte) *Block {
	c.key = newKey(key)
	return c
}

func encryptBlock(c *Block, dst, src []byte) { encrypt(c.key, dst, src) }
func decryptBlock(c *Block, dst, src []byte) { decrypt(c.key, dst, src) }
