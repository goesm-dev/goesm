// A function stored in a standard library struct's function field that the
// program reads through reflection and calls through reflect.Value.Call,
// which it looks up through reflection itself.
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
	field := reflect.ValueOf(http.DefaultTransport).Elem().FieldByName("Proxy")
	args := []reflect.Value{reflect.ValueOf(req)}
	res := reflect.ValueOf(field).MethodByName("Call").Call([]reflect.Value{reflect.ValueOf(args)})
	out := res[0].Interface().([]reflect.Value)
	fmt.Println(out[0].IsNil(), out[1].IsNil())
}
