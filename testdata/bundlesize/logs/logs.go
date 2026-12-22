// Package logs writes to standard error with package log and with fmt, but
// uses no os.File (see TestBundleSize).
package logs

import (
	"fmt"
	"log"
	"os"
)

// Add returns a + b and logs a negative sum.
func Add(a, b int) int {
	if a+b < 0 {
		log.Printf("%d + %d is negative", a, b)
	}
	if a+b > 1000 {
		fmt.Fprintf(os.Stderr, "%d + %d is large\n", a, b)
	}
	return a + b
}
