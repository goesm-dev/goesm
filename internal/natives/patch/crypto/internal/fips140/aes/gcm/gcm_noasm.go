//go:build goesm

// goesm's patch of package crypto/internal/fips140/aes/gcm: the runtime
// (runtime/src/aes.ts) encrypts and authenticates whole messages, with the
// host's ciphers where there are any and on int32 values elsewhere.
package gcm

import "crypto/internal/fips140/aes"

// sealAES encrypts plaintext into out and appends the tag of tagSize bytes.
func sealAES(k *aes.Key, tagSize int, out, nonce, plaintext, data []byte)

// openAES decrypts ciphertext, whose last tagSize bytes are the tag, into
// out, and reports whether the tag is right.
func openAES(k *aes.Key, tagSize int, out, nonce, ciphertext, data []byte) bool

func seal(out []byte, g *GCM, nonce, plaintext, data []byte) {
	sealAES(aes.KeyOf(&g.cipher), g.tagSize, out, nonce, plaintext, data)
}

func open(out []byte, g *GCM, nonce, ciphertext, data []byte) error {
	if !openAES(aes.KeyOf(&g.cipher), g.tagSize, out, nonce, ciphertext, data) {
		return errOpen
	}
	return nil
}
