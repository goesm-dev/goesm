// Command hashstate prints the states of hashes that MarshalBinary and
// AppendBinary give after messages of many lengths, and the hashes that go
// on from them.
package main

import (
	"bytes"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding"
	"encoding/gob"
	"fmt"
	"hash"
	"reflect"
)

type state interface {
	encoding.BinaryMarshaler
	encoding.BinaryAppender
	encoding.BinaryUnmarshaler
}

func message(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + n)
	}
	return b
}

func main() {
	for i, new := range []func() hash.Hash{md5.New, sha1.New, sha256.New224, sha256.New, sha512.New384, sha512.New, sha512.New512_224, sha512.New512_256} {
		fmt.Println(i)
		h, g := new(), new()
		for _, l := range []int{0, 1, 63, 64, 100, 128, 300, 1023, 1024, 1025, 5000} {
			h.Reset()
			h.Write(message(l))
			b, err := h.(state).MarshalBinary()
			fmt.Printf("%d %x %v\n", l, b, err)
			h.Write([]byte("more"))
			fmt.Println(g.(state).UnmarshalBinary(b))
			fmt.Printf("%x\n", g.Sum(nil))
			g.Write([]byte("more"))
			fmt.Printf("%x\n%x\n", g.Sum(nil), h.Sum(nil))
			b, err = g.(state).AppendBinary([]byte("state "))
			fmt.Printf("%x %v\n", b, err)
			g.Reset()
			g.Write(message(l))
			fmt.Printf("%x\n", g.Sum(nil))
		}

		// The state after a message of 2^61 - 1 bytes, whose length in bits
		// does not fit in 64 bits.
		b, _ := h.(state).MarshalBinary()
		copy(b[len(b)-8:], "\x1f\xff\xff\xff\xff\xff\xff\xff")
		fmt.Println(h.(state).UnmarshalBinary(b))
		fmt.Printf("%x\n", h.Sum(nil))
		h.Write([]byte("abcdefgh"))
		b, _ = h.(state).MarshalBinary()
		fmt.Printf("%x\n%x\n", h.Sum(nil), b)

		fmt.Println(h.(state).UnmarshalBinary(b[:len(b)-1]))
		fmt.Println(h.(state).UnmarshalBinary(b[:3]))
		b[3] ^= 0x40
		fmt.Println(h.(state).UnmarshalBinary(b))
		fmt.Printf("%x\n", h.Sum(nil))
	}

	// encoding/gob makes the digest that UnmarshalBinary fills.
	for _, h := range []hash.Hash{md5.New(), sha1.New(), sha256.New(), sha256.New224(), sha512.New()} {
		h.Write(message(100))
		gob.Register(h)
		var buf bytes.Buffer
		err := gob.NewEncoder(&buf).Encode(&h)
		var g hash.Hash
		if err == nil {
			err = gob.NewDecoder(&buf).Decode(&g)
		}
		if err != nil {
			fmt.Println(err)
			continue
		}
		g.Write([]byte("more"))
		h.Write([]byte("more"))
		fmt.Printf("%x\n%x\n", h.Sum(nil), g.Sum(nil))
	}
	for _, h := range []hash.Hash{md5.New(), sha1.New(), sha256.New()} {
		z := reflect.New(reflect.TypeOf(h).Elem()).Interface().(hash.Hash)
		z.Write(message(70))
		fmt.Printf("%x\n", z.Sum(nil))
		b, err := z.(state).MarshalBinary()
		fmt.Printf("%x %v\n", b, err)
		z.Reset()
	}
}
