// Package unusedvars uses one function of a package whose variables, set up
// by calls into the standard library, nothing uses (see TestBundleSize).
package unusedvars

import "bundlesize/unusedvars/feature"

func Label(n int) string { return feature.Label(n) }
