//go:build goesm

package aes

// cbcEncrypt encrypts src into dst and leaves the last block of dst in iv.
func cbcEncrypt(k *Key, iv *[BlockSize]byte, dst, src []byte)

// cbcDecrypt decrypts src into dst and leaves the last block of src in iv.
func cbcDecrypt(k *Key, iv *[BlockSize]byte, dst, src []byte)

func cryptBlocksEnc(b *Block, civ *[BlockSize]byte, dst, src []byte) {
	cbcEncrypt(b.key, civ, dst, src)
}

func cryptBlocksDec(b *Block, civ *[BlockSize]byte, dst, src []byte) {
	cbcDecrypt(b.key, civ, dst, src)
}
