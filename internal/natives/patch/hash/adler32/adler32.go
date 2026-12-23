//go:build goesm

// goesm's patch of package hash/adler32.
package adler32

// Add p to the running checksum d (runtime/src/flate.ts).
func update(d digest, p []byte) digest
