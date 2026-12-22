// A function stored in a standard library struct's function field that the
// program reads through reflection and calls as the Func of a reflect.Method
// that a reflective call of reflect.Value's Set sets.
package main

import (
	"fmt"
	"net/http"
	"reflect"
)

func main() {
	req, err := http.NewRequest("GET", "http://localhost/", nil)
	if err != nil {
		panic(err)
	}
	var m reflect.Method
	field := reflect.ValueOf(http.DefaultTransport).Elem().FieldByName("Proxy")
	target := reflect.ValueOf(&m).Elem().FieldByName("Func")
	reflect.ValueOf(target).MethodByName("Set").Call([]reflect.Value{reflect.ValueOf(reflect.ValueOf(field))})
	out := m.Func.Call([]reflect.Value{reflect.ValueOf(req)})
	fmt.Println(out[0].IsNil(), out[1].IsNil())
}
