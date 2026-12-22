//go:build goesm

package aes

// ctrXOR xors src with the key stream of the counter hi<<64 | lo from byte
// offset on into dst.
func ctrXOR(k *Key, dst, src []byte, lo, hi, offset uint64)

func (c *CTR) XORKeyStreamAt(dst, src []byte, offset uint64) {
	if len(dst) < len(src) {
		panic("crypto/aes: len(dst) < len(src)")
	}
	dst = dst[:len(src)]
	if alias.InexactOverlap(dst, src) {
		panic("crypto/aes: invalid buffer overlap")
	}
	fips140.RecordApproved()
	ctrXOR(c.b.key, dst, src, c.ivlo, c.ivhi, offset)
}
