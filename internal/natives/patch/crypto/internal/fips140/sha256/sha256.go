//go:build goesm

// goesm's patch of package crypto/internal/fips140/sha256: the runtime keeps the state of a hash,
// which hashes with the host's SHA-2 where there is one and on int32 values
// elsewhere.
package sha256

// state is a HashState of the runtime (runtime/src/hash.ts).
type state struct{}

// newState returns a state for d, like that of a zero Digest if zero.
func newState(zero bool, d *Digest, is224 bool) *state

// write adds p to the hash, sum stores the hash of what it was given, and
// save and load are for MarshalBinary and UnmarshalBinary.
func write(s *state, p []byte)
func reset(s *state)
func clone(s *state) *state
func sum(s *state, out *[size]byte)
func save(s *state, out *[marshaledSize - len(magic256)]byte)
func load(s *state, b []byte)

// unused has the fields of what this patch replaces, which still has to
// compile.
type unused struct {
	h   [8]uint32
	x   [chunk]byte
	nx  int
	len uint64
}

// Digest is a SHA-224 or SHA-256 [hash.Hash] implementation.
type Digest struct {
	st    *state
	is224 bool // mark if this digest is SHA-224
	*unused
}

func (d *Digest) AppendBinary(b []byte) ([]byte, error) {
	if d.is224 {
		b = append(b, magic224...)
	} else {
		b = append(b, magic256...)
	}
	var out [marshaledSize - len(magic256)]byte
	save(d.state(), &out)
	return append(b, out[:]...), nil
}

func (d *Digest) UnmarshalBinary(b []byte) error {
	if len(b) < len(magic224) || (d.is224 && string(b[:len(magic224)]) != magic224) || (!d.is224 && string(b[:len(magic256)]) != magic256) {
		return errors.New("crypto/sha256: invalid hash state identifier")
	}
	if len(b) != marshaledSize {
		return errors.New("crypto/sha256: invalid hash state size")
	}
	load(d.state(), b[len(magic224):])
	return nil
}

func (d *Digest) Clone() (hash.Cloner, error) {
	return &Digest{st: clone(d.state()), is224: d.is224}, nil
}

// state returns the state of d. A digest that did not come from New, as
// encoding/gob makes one to call UnmarshalBinary, gets it here.
func (d *Digest) state() *state {
	if d.st == nil {
		d.st = newState(true, d, d.is224)
	}
	return d.st
}

func (d *Digest) Reset() {
	if d.st == nil {
		d.st = newState(false, d, d.is224)
	} else {
		reset(d.st)
	}
}

func (d *Digest) Write(p []byte) (nn int, err error) {
	write(d.state(), p)
	return len(p), nil
}

func (d *Digest) Sum(in []byte) []byte {
	fips140.RecordApproved()
	var hash [size]byte
	sum(d.state(), &hash)
	return append(in, hash[:d.Size()]...)
}
