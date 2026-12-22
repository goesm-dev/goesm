// A function stored in a standard library struct's function field that the
// program reads through reflection and calls as the Func of a reflect.Method
// it converts from another type, whose Func reflection sets.
package main

import (
	"fmt"
	"net/http"
	"reflect"
)

type method reflect.Method

func main() {
	req, err := http.NewRequest("GET", "http://localhost/", nil)
	if err != nil {
		panic(err)
	}
	var m method
	field := reflect.ValueOf(http.DefaultTransport).Elem().FieldByName("Proxy")
	reflect.ValueOf(&m).Elem().FieldByName("Func").Set(reflect.ValueOf(field))
	out := reflect.Method(m).Func.Call([]reflect.Value{reflect.ValueOf(req)})
	fmt.Println(out[0].IsNil(), out[1].IsNil())
}
