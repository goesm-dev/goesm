//go:build goesm

// goesm's patch of package crypto/internal/fips140/check: the gc linker
// records the FIPS 140 module's code and data sections (Linkinfo) for this
// init to checksum, but a goesm program has no address space to read them
// from, so the module cannot be verified and FIPS 140 mode cannot be enabled.
package check

// requested reports whether the GODEBUG environment variable asks for FIPS
// 140 mode. The runtime reads it (natives.ts), as fips140.Enabled would keep
// internal/godebug in every program that imports a package of crypto.
func requested() bool

func init() {
	if requested() {
		panic("fips140: goesm cannot verify the FIPS 140 module")
	}
}
