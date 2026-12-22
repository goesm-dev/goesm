//go:build goesm

package aes

type blockExpanded struct {
	key *Key

	// Only what this patch replaces, which still has to compile, uses these.
	rounds   int
	enc, dec []uint32
}
