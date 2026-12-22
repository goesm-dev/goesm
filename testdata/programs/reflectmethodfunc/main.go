// A function stored in a standard library struct's function field that the
// program reads through reflection and calls as the Func of a reflect.Method
// it converts from another struct type.
package main

import (
	"fmt"
	"net/http"
	"reflect"
)

type method struct {
	Name    string
	PkgPath string
	Type    reflect.Type
	Func    reflect.Value
	Index   int
}

func main() {
	req, err := http.NewRequest("GET", "http://localhost/", nil)
	if err != nil {
		panic(err)
	}
	m := reflect.Method(method{Func: reflect.ValueOf(http.DefaultTransport).Elem().FieldByName("Proxy")})
	out := m.Func.Call([]reflect.Value{reflect.ValueOf(req)})
	fmt.Println(out[0].IsNil(), out[1].IsNil())
}
