//go:build goesm

package impl

// ProtoMessageInfo is the original.
func (m *messageState) ProtoMessageInfo() *MessageInfo {
	return m.messageInfo()
}

// GoesmOneofWrappers returns pointers to the wrapper types of the message's
// oneofs, for the runtime's protojson (see the patch of protojson's
// encode.go).
func (m *messageState) GoesmOneofWrappers() []interface{} {
	return m.messageInfo().OneofWrappers
}
