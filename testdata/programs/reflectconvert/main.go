// A function stored in a standard library struct's function field that the
// program reads through reflection, converts to the type of a field of its
// own and calls by a method of that type.
package main

import (
	"fmt"
	"net/http"
	"net/url"
	"reflect"
)

type proxy func(*http.Request) (*url.URL, error)

func (p proxy) Invoke(req *http.Request) bool {
	u, err := p(req)
	return u == nil && err == nil
}

type hooks struct{ Proxy proxy }

func main() {
	req, err := http.NewRequest("GET", "http://localhost/", nil)
	if err != nil {
		panic(err)
	}
	field := reflect.ValueOf(http.DefaultTransport).Elem().FieldByName("Proxy")
	p := field.Convert(reflect.TypeOf(hooks{}).Field(0).Type)
	fmt.Println(p.MethodByName("Invoke").Call([]reflect.Value{reflect.ValueOf(req)})[0].Bool())
}
