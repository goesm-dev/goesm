// Command hashes prints hashes, HMACs and derived keys of messages of many
// lengths, written at once and in parts, some of which are cloned. The
// program never calls MarshalBinary, so the host may hash the long ones;
// see hashstate.
package main

import (
	"bytes"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/md5"
	"crypto/pbkdf2"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha3"
	"crypto/sha512"
	"errors"
	"fmt"
	"hash"
	"io"
)

var hashes = []struct {
	name string
	new  func() hash.Hash
}{
	{"md5", md5.New},
	{"sha1", sha1.New},
	{"sha224", sha256.New224},
	{"sha256", sha256.New},
	{"sha384", sha512.New384},
	{"sha512", sha512.New},
	{"sha512/224", sha512.New512_224},
	{"sha512/256", sha512.New512_256},
}

// lengths are around the ends of blocks and of what the runtime keeps to
// hash at once.
var lengths = []int{0, 1, 55, 56, 57, 63, 64, 65, 111, 112, 113, 127, 128, 129, 191, 256, 257, 511, 1000, 1023, 1024, 1025, 1100, 4096, 65535, 65537, 70001}

func message(n int) []byte {
	b := make([]byte, n)
	x := uint32(n)
	for i := range b {
		x = x*1103515245 + 12345
		b[i] = byte(x >> 16)
	}
	return b
}

// sums hashes the sums of all messages written in parts of n bytes, or at
// once for n = 0.
func sums(new func() hash.Hash, n int) []byte {
	all := new()
	h := new()
	for _, l := range lengths {
		h.Reset()
		m := message(l)
		if n == 0 {
			h.Write(m)
		}
		for i := 0; n > 0 && i < len(m); i += n {
			h.Write(m[i:min(i+n, len(m))])
			if i/n == 2 {
				all.Write(h.Sum(nil)) // must not change h
			}
		}
		all.Write(h.Sum([]byte("prefix")))
	}
	return all.Sum(nil)
}

func clones(new func() hash.Hash) {
	h := new()
	for _, l := range []int{10, 100, 1000, 3000} {
		h.Write(message(l))
		c, err := h.(hash.Cloner).Clone()
		if err != nil {
			fmt.Println(err)
			return
		}
		h.Write([]byte("one"))
		c.Write([]byte("other"))
		fmt.Printf("  %x %x\n", h.Sum(nil)[:8], c.Sum(nil)[:8])
		h = c
	}
}

func macs(new func() hash.Hash) {
	all := new()
	for _, k := range []int{0, 5, 32, 64, 65, 128, 129, 300} {
		m := hmac.New(new, message(k))
		for _, l := range lengths[:len(lengths)-1] {
			m.Write(message(l))
			all.Write(m.Sum(nil))
			if l%2 == 0 {
				m.Reset()
			}
		}
		c, err := m.(hash.Cloner).Clone()
		if err != nil {
			fmt.Println(err)
			continue
		}
		c.Write([]byte("more"))
		all.Write(c.Sum(m.Sum(nil)))
	}
	fmt.Printf("  %x\n", all.Sum(nil))
}

// plain is a hash without a Clone method.
type plain struct{ hash.Hash }

func main() {
	all()

	// The runtime loads node:crypto only once it has hashed 512 KiB. These
	// states are older.
	olds := make([]hash.Hash, 0, 2*len(hashes))
	for _, h := range hashes {
		for _, n := range []int{100, 3000} {
			old := h.new()
			old.Write(message(n))
			olds = append(olds, old)
		}
	}
	fmt.Printf("%x\n", sha256.Sum256(make([]byte, 1<<20)))
	for _, old := range olds {
		fmt.Printf("%x", old.Sum(nil))
		old.Write(message(7))
		fmt.Printf(" %x", old.Sum(nil))
		old.Write(message(2000))
		fmt.Printf(" %x", old.Sum(nil))
		old.Reset()
		fmt.Printf(" %x\n", old.Sum(nil))
	}
	all()
}

func all() {
	for _, h := range hashes {
		fmt.Println(h.name, h.new().Size(), h.new().BlockSize())
		for _, n := range []int{0, 1, 7, 64, 100, 128, 1024, 1500} {
			fmt.Printf("  %d %x\n", n, sums(h.new, n))
		}
		clones(h.new)
		macs(h.new)
		macs(func() hash.Hash { return plain{h.new()} })
		for _, l := range []int{1, 20, 64, 131} {
			for _, iter := range []int{-1, 1, 2, 50} {
				k, err := pbkdf2.Key(h.new, string(message(l)), message(iter+8), iter, l)
				fmt.Printf("  %d %d %x %d %v\n", l, iter, k[:min(8, l)], cap(k), err)
			}
		}
		if _, err := pbkdf2.Key(h.new, "password", nil, 1, 0); err != nil {
			fmt.Println(" ", err)
		}
		k, err := hkdf.Key(h.new, []byte("secret"), []byte("salt"), "info", 50)
		fmt.Printf("  %x %v\n", k, err)
	}
	k, err := pbkdf2.Key(sha3.New256, "password", []byte("salt"), 3, 40)
	fmt.Printf("%x %v\n", k, err)
	k, err = pbkdf2.Key(func() hash.Hash { return plain{sha256.New()} }, "password", []byte("salt"), 3, 40)
	fmt.Printf("%x %v\n", k, err)

	for _, l := range lengths {
		m := message(l)
		if a, b := sha1.Sum(m), md5.Sum(m); l%2 == 0 {
			fmt.Printf("%d %x %x\n", l, a, b)
		}
		fmt.Printf("%x %x %x\n", sha256.Sum256(m), sha256.Sum224(m), sha512.Sum384(m))
		fmt.Printf("%x %x %x\n", sha512.Sum512(m), sha512.Sum512_224(m), sha512.Sum512_256(m))
		array := [8]byte(append(m, "01234567"...))
		fmt.Printf("%x %x\n", sha256.Sum256(array[2:7]), sha256.Sum256(nil))
		h := sha1.New().(interface {
			hash.Hash
			ConstantTimeSum([]byte) []byte
		})
		h.Write(m)
		fmt.Printf("%x", h.ConstantTimeSum([]byte{1}))
		h.Write(m)
		fmt.Printf(" %x", h.ConstantTimeSum(nil))
		h.Reset()
		h.Write(m)
		fmt.Printf(" %x\n", h.Sum(nil))
	}

	h := sha256.New()
	n, err := io.Copy(h, bytes.NewReader(message(100000)))
	fmt.Printf("%x %d %v\n", h.Sum(nil), n, err)
	mac := hmac.New(sha256.New, []byte("key"))
	mac.Write([]byte("message"))
	fmt.Println(hmac.Equal(mac.Sum(nil), mac.Sum(nil)), hmac.Equal(mac.Sum(nil), h.Sum(nil)))
	_, err = hmac.New(func() hash.Hash { return plain{sha256.New()} }, nil).(hash.Cloner).Clone()
	fmt.Println(err, errors.Is(err, errors.ErrUnsupported))
}
