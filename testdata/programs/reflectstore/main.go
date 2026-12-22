// A function stored in a standard library struct's function field that the
// program reads through reflection, which stores it in a field of a struct of
// its own that the program calls.
package main

import (
	"fmt"
	"net/http"
	"net/url"
	"reflect"
)

type hooks struct {
	Proxy func(*http.Request) (*url.URL, error)
}

func main() {
	req, err := http.NewRequest("GET", "http://localhost/", nil)
	if err != nil {
		panic(err)
	}
	var h hooks
	field := reflect.ValueOf(http.DefaultTransport).Elem().FieldByName("Proxy")
	reflect.ValueOf(&h).Elem().Field(0).Set(field)
	u, err := h.Proxy(req)
	fmt.Println(u == nil, err == nil)
}
