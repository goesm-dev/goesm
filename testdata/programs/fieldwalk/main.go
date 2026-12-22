// Code outside the standard library that follows the fields of values and
// types with reflection, exported or not: through pointers, interface
// values, and the parameters and results of functions and methods. Each case
// has struct types that no other case uses, and reads the fields of a type
// that the compiler sees only this way (see fieldtables).
package main

import (
	"fmt"
	"reflect"
)

type root struct {
	ptr   *viaPtr
	list  []*viaList
	table map[string]*viaMap
	ch    chan *viaChan
	iface doer
	fn    func(*viaParam) *viaResult
	meth  *withMethods
}
type viaPtr struct{ next *viaPtrPtr }
type viaPtrPtr struct{ a int }
type viaList struct{ b int }
type viaMap struct{ c int }
type viaChan struct{ d int }
type doer interface{ do(*viaIfaceParam) }
type viaIfaceParam struct{ e int }
type viaParam struct{ f int }
type viaResult struct{ g int }
type withMethods struct{ h int }
type viaMethod struct{ i int }
type impl struct{ in *viaImpl }
type viaImpl struct{ j int }

func (*withMethods) Do(*viaMethod) {}
func (impl) do(*viaIfaceParam)     {}

func walk(t reflect.Type, seen map[reflect.Type]bool) {
	if seen[t] {
		return
	}
	seen[t] = true
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Chan:
		walk(t.Elem(), seen)
	case reflect.Map:
		walk(t.Key(), seen)
		walk(t.Elem(), seen)
	case reflect.Func:
		for i := range t.NumIn() {
			walk(t.In(i), seen)
		}
		for i := range t.NumOut() {
			walk(t.Out(i), seen)
		}
	case reflect.Struct:
		for i := range t.NumField() {
			f := t.Field(i)
			fmt.Println(t, f.Name, f.Type)
			walk(f.Type, seen)
		}
	}
	for i := range t.NumMethod() {
		walk(t.Method(i).Type, seen)
	}
}

func main() {
	walk(reflect.TypeOf(root{}), map[reflect.Type]bool{})
	v := reflect.ValueOf(root{iface: impl{&viaImpl{7}}})
	in := v.FieldByName("iface").Elem().Field(0).Elem()
	fmt.Println(in.Type(), in.Field(0).Int())
}
