// Package jsonindent formats JSON text, which goesm does without json v2's
// encoder.
package jsonindent

import (
	"bytes"
	"encoding/json"
)

// Format returns the JSON text s indented, or without spaces if indent is
// empty.
func Format(s, indent string) (string, error) {
	var b bytes.Buffer
	if indent == "" {
		err := json.Compact(&b, []byte(s))
		return b.String(), err
	}
	err := json.Indent(&b, []byte(s), "", indent)
	return b.String(), err
}
