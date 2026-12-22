//go:build goesm

// Package godebug is goesm's replacement for the standard library's
// internal/godebug package. The gc implementation keeps a cache of settings
// that the runtime updates when $GODEBUG changes, counts the uses of
// non-default settings for runtime/metrics, checks the names against the
// table of internal/godebugs and turns settings of the form
// name=value#pattern on for the call stacks that match the pattern
// (internal/bisect). Here the environment is the one the program started
// with, there are no metrics and no call stacks, and a Setting reads its value
// from the text of $GODEBUG.
package godebug

// A Setting is a single setting in the $GODEBUG environment variable.
type Setting struct {
	name string
}

// New returns a new Setting for the $GODEBUG setting with the given name.
// A name that starts with # is of an undocumented setting. The # is not part
// of the key used in $GODEBUG.
func New(name string) *Setting {
	return &Setting{name: name}
}

// Name returns the name of the setting.
func (s *Setting) Name() string {
	if s.name != "" && s.name[0] == '#' {
		return s.name[1:]
	}
	return s.name
}

// Undocumented reports whether this is an undocumented setting.
func (s *Setting) Undocumented() bool {
	return s.name != "" && s.name[0] == '#'
}

// String returns a printable form for the setting: name=value.
func (s *Setting) String() string {
	return s.Name() + "=" + s.Value()
}

// IncNonDefault increments the non-default behavior counter associated with
// the given setting, which goesm does not have.
func (s *Setting) IncNonDefault() {}

// Value returns the current value for the GODEBUG setting s: that of the last
// name=value of its name in $GODEBUG, or "". A setting for some call stacks
// only, name=value#pattern, is off.
func (s *Setting) Value() string {
	return value(s.Name())
}

// value returns the value of the setting name.
func value(name string) string
