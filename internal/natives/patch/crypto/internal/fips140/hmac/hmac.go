//go:build goesm

// goesm's patch of package crypto/internal/fips140/hmac: the host computes
// the outer hash together with the inner one. Reset keeps the states after
// the pads with Clone rather than MarshalBinary, which the host's hash
// functions do not have (see newHash in runtime/src/hash.ts), and which this
// package must not make reachable.
package hmac

type HMAC struct {
	// opad and ipad may share underlying storage with HMAC clones.
	opad, ipad   []byte
	outer, inner hash.Hash

	// If marshaled is true, padded are the states of outer and inner after
	// opad and ipad.
	marshaled                bool
	outerPadded, innerPadded hash.Cloner

	// forHKDF and keyLen are stored to inform the service indicator decision.
	forHKDF bool
	keyLen  int
}

// sum stores the hash of opad and the hash of what inner was given in out,
// and reports whether it did: if the host computes the hash of inner.
func sum(inner hash.Hash, opad []byte, out *[64]byte) bool

func (h *HMAC) Sum(in []byte) []byte {
	// Per FIPS 140-3 IG C.M, key lengths below 112 bits are only allowed for
	// legacy use (i.e. verification only) and we don't support that. However,
	// HKDF-Extract uses the HMAC key for the salt, which is allowed to be shorter.
	if h.keyLen < 112/8 && !h.forHKDF {
		fips140.RecordNonApproved()
	}
	switch h.inner.(type) {
	case *sha256.Digest, *sha512.Digest, *sha3.Digest:
	default:
		fips140.RecordNonApproved()
	}

	var out [64]byte
	if sum(h.inner, h.opad, &out) {
		return append(in, out[:h.outer.Size()]...)
	}

	origLen := len(in)
	in = h.inner.Sum(in)

	if h.marshaled {
		h.outer = clone(h.outerPadded)
	} else {
		h.outer.Reset()
		h.outer.Write(h.opad)
	}
	h.outer.Write(in[origLen:])
	return h.outer.Sum(in[:origLen])
}

func (h *HMAC) Reset() {
	if h.marshaled {
		h.inner = clone(h.innerPadded)
		return
	}

	h.inner.Reset()
	h.inner.Write(h.ipad)

	// If the underlying hash can be cloned, we can save some time by keeping
	// the hash state now, and restoring it on future calls to Reset and Sum
	// instead of writing ipad/opad every time.
	//
	// We do this on Reset to avoid slowing down the common single-use case.
	if inner, ok := h.inner.(hash.Cloner); ok {
		if outer, ok := h.outer.(hash.Cloner); ok {
			ic, err := inner.Clone()
			if err != nil {
				return
			}
			outer.Reset()
			outer.Write(h.opad)
			oc, err := outer.Clone()
			if err != nil {
				return
			}
			h.innerPadded, h.outerPadded, h.marshaled = ic, oc, true
		}
	}
}

func clone(h hash.Cloner) hash.Hash {
	c, err := h.Clone()
	if err != nil {
		panic(err)
	}
	return c
}
