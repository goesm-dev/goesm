// Command aesmodes encrypts and decrypts messages of many lengths with AES
// in the modes of crypto/cipher.
package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
)

func message(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + i>>8 + n)
	}
	return b
}

// show returns b, or the hash of a long b.
func show(b []byte) string {
	if len(b) <= 48 {
		return hex.EncodeToString(b)
	}
	return fmt.Sprintf("%d:%x", len(b), sha256.Sum256(b))
}

func try(name string, f func()) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Println(name, "panics:", r)
		}
	}()
	f()
}

func block(n int) cipher.Block {
	b, err := aes.NewCipher(message(n))
	if err != nil {
		panic(err)
	}
	return b
}

func blocks() {
	for _, n := range []int{0, 15, 17, 33} {
		_, err := aes.NewCipher(message(n))
		fmt.Println(err)
	}
	for _, n := range []int{16, 24, 32} {
		b := block(n)
		x := message(20)
		for range 100 {
			b.Encrypt(x, x)
		}
		fmt.Println(n, show(x))
		y := make([]byte, 18)
		b.Decrypt(y, x)
		fmt.Println(show(y))
		for range 100 {
			b.Decrypt(x, x)
		}
		fmt.Println(show(x))
		try("a short block", func() { b.Encrypt(x, x[:15]) })
		try("a short output", func() { b.Decrypt(x[:15], x) })
		try("an overlap", func() { b.Encrypt(x[1:], x) })
	}
}

func cbc() {
	for _, n := range []int{16, 24, 32} {
		b := block(n)
		iv := message(16)
		enc, dec := cipher.NewCBCEncrypter(b, iv), cipher.NewCBCDecrypter(b, iv)
		for _, l := range []int{16, 0, 32, 112, 128, 144, 16, 1024, 4096, 48} {
			m := message(l)
			c := make([]byte, l+3)
			enc.CryptBlocks(c, m)
			fmt.Println(n, l, show(c))
			d := bytes.Clone(c[:l])
			dec.CryptBlocks(d, d)
			fmt.Println(bytes.Equal(d, m))
			enc.CryptBlocks(m, m)
			dec.CryptBlocks(c, m)
			fmt.Println(show(m), show(c))
		}
		var in [160]byte
		enc.CryptBlocks(in[:], in[:])
		fmt.Println(show(in[:]))
		try("half a block", func() { enc.CryptBlocks(in[:], in[:24]) })
		try("a short output", func() { dec.CryptBlocks(in[:16], in[16:48]) })
		try("an overlap", func() { dec.CryptBlocks(in[1:], in[:16]) })
	}
}

func ctr() {
	for _, n := range []int{16, 24, 32} {
		b := block(n)
		for _, iv := range []string{
			"000102030405060708090a0b0c0d0e0f",
			"00000000000000000000000000fffffe",
			"000000000000000000000000ffffffff",
			"0123456789abcdefffffffffffffffff",
			"fffffffffffffffffffffffffffffffe",
		} {
			v, _ := hex.DecodeString(iv)
			s := cipher.NewCTR(b, v)
			for _, l := range []int{1, 0, 14, 1, 16, 33, 127, 128, 131, 5, 1000, 3000, 7} {
				m := message(l)
				c := make([]byte, l+1)
				s.XORKeyStream(c, m)
				fmt.Println(n, l, show(c))
			}
			all := message(4463)
			cipher.NewCTR(b, v).XORKeyStream(all, all)
			fmt.Println(show(all), show(all[:48]))
		}
		var in [48]byte
		s := cipher.NewCTR(b, make([]byte, 16))
		try("a short output", func() { s.XORKeyStream(in[:3], in[:4]) })
		try("an overlap", func() { s.XORKeyStream(in[1:], in[:4]) })
	}
}

func gcm() {
	for _, n := range []int{16, 24, 32} {
		b := block(n)
		for _, nonce := range []int{12, 1, 8, 13, 16, 17, 60, 200} {
			a, err := cipher.NewGCMWithNonceSize(b, nonce)
			if err != nil {
				panic(err)
			}
			seals(a, []int{0, 1, 16, 100, 127, 128, 700}, []int{0, 1, 16, 130})
		}
		for tag := 12; tag <= 16; tag++ {
			a, err := cipher.NewGCMWithTagSize(b, tag)
			if err != nil {
				panic(err)
			}
			seals(a, []int{0, 15, 17, 129, 5000}, []int{0, 20})
		}
	}

	// The first counter of this nonce ends in fffffffe, and the ends of
	// counters overflow without a carry.
	a, _ := cipher.NewGCMWithNonceSize(block(16), 16)
	nonce, _ := hex.DecodeString("c6931b9ecc7f801b3d4ba5145ae6c233")
	fmt.Println(show(a.Seal(nil, nonce, make([]byte, 32), nil)), show(a.Seal(nil, nonce, make([]byte, 320), nil)))

	_, err := cipher.NewGCMWithTagSize(block(16), 11)
	fmt.Println(err)
	a, _ = cipher.NewGCM(block(16))
	try("a short nonce", func() { a.Seal(nil, nonce[:11], nil, nil) })
	buf := make([]byte, 100)
	try("an overlap", func() { a.Seal(buf[1:1], nonce[:12], buf[:20], nil) })
	try("an overlap of the data", func() { a.Seal(buf[:0], nonce[:12], buf[:20], buf[10:20]) })
	fmt.Println(a.Open(nil, nonce[:12], buf[:15], nil))

	r, _ := cipher.NewGCMWithRandomNonce(block(32))
	for _, l := range []int{0, 5, 128, 1000} {
		c := r.Seal(nil, nil, message(l), []byte("data"))
		p, err := r.Open(nil, nil, c, []byte("data"))
		fmt.Println(len(c), bytes.Equal(p, message(l)), err)
	}
}

func seals(a cipher.AEAD, texts, datas []int) {
	nonce := message(a.NonceSize())
	for _, l := range texts {
		for _, d := range datas {
			m, data := message(l), message(d)
			c := a.Seal([]byte("pre"), nonce, m, data)
			fmt.Println(a.NonceSize(), a.Overhead(), l, d, show(c))
			c = c[3:]
			p, err := a.Open([]byte("pre"), nonce, c, data)
			fmt.Println(bytes.Equal(p[3:], m), err)

			// In place, and then with a wrong tag, text or data.
			m = append(m, make([]byte, a.Overhead())...)
			fmt.Println(bytes.Equal(a.Seal(m[:0], nonce, m[:l], data), c))
			_, err = a.Open(m[:0], nonce, m, data)
			fmt.Println(bytes.Equal(m[:l], message(l)), err)
			for _, i := range []int{0, l, len(c) - 1} {
				w := bytes.Clone(c)
				w[i] ^= 0x10
				p, err := a.Open(w[:0], nonce, w, data)
				fmt.Print(p == nil, " ", err, " ", bytes.Count(w[:l], []byte{0}) == l, " ")
			}
			_, err = a.Open(nil, nonce, c, append(data, 0))
			fmt.Println(err)
		}
	}
}

// others uses the cipher one block at a time.
func others() {
	b := block(24)
	iv := message(16)
	for _, l := range []int{5, 16, 300} {
		m := message(l)
		cipher.NewCFBEncrypter(b, iv).XORKeyStream(m, m)
		fmt.Println(show(m))
		cipher.NewCFBDecrypter(b, iv).XORKeyStream(m, m)
		fmt.Println(bytes.Equal(m, message(l)))
		cipher.NewOFB(b, iv).XORKeyStream(m, m)
		fmt.Println(show(m))
	}
	var out bytes.Buffer
	w := cipher.StreamWriter{S: cipher.NewCTR(b, iv), W: &out}
	for i := range 40 {
		w.Write([]byte(strings.Repeat("x", i)))
	}
	fmt.Println(show(out.Bytes()))

	// A block is a value: a copy and its uses have the same key.
	x := binary.BigEndian.AppendUint64(nil, 1<<63|5)
	x = append(x, x...)
	c := b
	c.Encrypt(x, x)
	b.Decrypt(x, x)
	fmt.Println(show(x))
}

func main() {
	blocks()
	// The runtime loads node:crypto only once it has hashed or encrypted some
	// hundred kilobytes.
	for range 2 {
		cbc()
		ctr()
		gcm()
		others()
		sha256.Sum256(make([]byte, 1<<20))
	}
}
