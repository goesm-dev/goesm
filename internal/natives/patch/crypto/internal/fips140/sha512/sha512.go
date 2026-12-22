//go:build goesm

// goesm's patch of package crypto/internal/fips140/sha512: the runtime keeps the state of a hash,
// which hashes with the host's SHA-2 where there is one and on int32 values
// elsewhere.
package sha512

// state is a HashState of the runtime (runtime/src/hash.ts).
type state struct{}

// newState returns a state for d.
func newState(d *Digest, size int) *state

// write adds p to the hash, sum stores the hash of what it was given, and
// save and load are for MarshalBinary and UnmarshalBinary.
func write(s *state, p []byte)
func reset(s *state)
func clone(s *state) *state
func sum(s *state, out *[size512]byte)
func save(s *state, out *[marshaledSize - len(magic512)]byte)
func load(s *state, b []byte)

// unused has the fields of what this patch replaces, which still has to
// compile.
type unused struct {
	h   [8]uint64
	x   [chunk]byte
	nx  int
	len uint64
}

// Digest is a SHA-384, SHA-512, SHA-512/224, or SHA-512/256 [hash.Hash]
// implementation.
type Digest struct {
	st   *state
	size int // size224, size256, size384, or size512
	*unused
}

func (d *Digest) Reset() {
	if d.st == nil {
		d.st = newState(d, d.size)
	} else {
		reset(d.st)
	}
}

func (d *Digest) magic() string {
	switch d.size {
	case size384:
		return magic384
	case size224:
		return magic512_224
	case size256:
		return magic512_256
	case size512:
		return magic512
	default:
		panic("unknown size")
	}
}

func (d *Digest) AppendBinary(b []byte) ([]byte, error) {
	b = append(b, d.magic()...)
	var out [marshaledSize - len(magic512)]byte
	save(d.st, &out)
	return append(b, out[:]...), nil
}

func (d *Digest) UnmarshalBinary(b []byte) error {
	if len(b) < len(magic512) || string(b[:len(magic512)]) != d.magic() {
		return errors.New("crypto/sha512: invalid hash state identifier")
	}
	if len(b) != marshaledSize {
		return errors.New("crypto/sha512: invalid hash state size")
	}
	load(d.st, b[len(magic512):])
	return nil
}

func (d *Digest) Clone() (hash.Cloner, error) {
	return &Digest{st: clone(d.st), size: d.size}, nil
}

func (d *Digest) Write(p []byte) (nn int, err error) {
	write(d.st, p)
	return len(p), nil
}

func (d *Digest) Sum(in []byte) []byte {
	fips140.RecordApproved()
	var hash [size512]byte
	sum(d.st, &hash)
	return append(in, hash[:d.size]...)
}
