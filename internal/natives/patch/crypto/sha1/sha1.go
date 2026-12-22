//go:build goesm

// goesm's patch of package crypto/sha1: the runtime keeps the state of a hash, which
// hashes with the host's SHA-1 where there is one and on int32 values elsewhere.
package sha1

// state is a HashState of the runtime (runtime/src/hash.ts).
type state struct{}

// newState returns a state for d, like that of a zero digest if zero.
func newState(zero bool, d *digest) *state

// once stores the hash of data in out.
func once(data []byte, out *[Size]byte)

// constantTimeSum is sum in a time that does not depend on how many bytes of
// the last block there are.
func constantTimeSum(s *state, out *[Size]byte)

// write adds p to the hash, sum stores the hash of what it was given, and
// save and load are for MarshalBinary and UnmarshalBinary.
func write(s *state, p []byte)
func reset(s *state)
func clone(s *state) *state
func sum(s *state, out *[Size]byte)
func save(s *state, out *[marshaledSize - len(magic)]byte)
func load(s *state, b []byte)

// unused has the fields of what this patch replaces, which still has to
// compile.
type unused struct {
	h   [5]uint32
	x   [chunk]byte
	nx  int
	len uint64
}

// digest represents the partial evaluation of a checksum.
type digest struct {
	st *state
	*unused
}

// state returns the state of d. A digest that did not come from New, as
// encoding/gob makes one to call UnmarshalBinary, gets it here.
func (d *digest) state() *state {
	if d.st == nil {
		d.st = newState(true, d)
	}
	return d.st
}

func (d *digest) Reset() {
	if d.st == nil {
		d.st = newState(false, d)
	} else {
		reset(d.st)
	}
}

func (d *digest) AppendBinary(b []byte) ([]byte, error) {
	b = append(b, magic...)
	var out [marshaledSize - len(magic)]byte
	save(d.state(), &out)
	return append(b, out[:]...), nil
}

func (d *digest) UnmarshalBinary(b []byte) error {
	if len(b) < len(magic) || string(b[:len(magic)]) != magic {
		return errors.New("crypto/sha1: invalid hash state identifier")
	}
	if len(b) != marshaledSize {
		return errors.New("crypto/sha1: invalid hash state size")
	}
	load(d.state(), b[len(magic):])
	return nil
}

func (d *digest) Clone() (hash.Cloner, error) {
	return &digest{st: clone(d.state())}, nil
}

func (d *digest) Write(p []byte) (nn int, err error) {
	if fips140only.Enforced() {
		return 0, errors.New("crypto/sha1: use of SHA-1 is not allowed in FIPS 140-only mode")
	}
	write(d.state(), p)
	return len(p), nil
}

func (d *digest) Sum(in []byte) []byte {
	hash := d.checkSum()
	return append(in, hash[:]...)
}

func (d *digest) checkSum() (hash [Size]byte) {
	if fips140only.Enforced() {
		panic("crypto/sha1: use of SHA-1 is not allowed in FIPS 140-only mode")
	}
	sum(d.state(), &hash)
	return
}

func (d *digest) constSum() (hash [Size]byte) {
	if fips140only.Enforced() {
		panic("crypto/sha1: use of SHA-1 is not allowed in FIPS 140-only mode")
	}
	constantTimeSum(d.state(), &hash)
	return
}

// Sum returns the SHA-1 checksum of the data.
func Sum(data []byte) (hash [Size]byte) {
	if fips140only.Enforced() {
		panic("crypto/sha1: use of SHA-1 is not allowed in FIPS 140-only mode")
	}
	once(data, &hash)
	return
}
