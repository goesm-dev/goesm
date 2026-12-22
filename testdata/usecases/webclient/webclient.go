// Package webclient calls the Connect service as a web page does, with one
// unary call in the Connect protocol. TestUseCaseWebClient calls it and
// bounds its bundle.
package webclient

import (
	"context"
	"net/http"

	"connectrpc.com/connect"
	greetv1 "usecases/gen/greet/v1"
	"usecases/gen/greet/v1/greetv1connect"
)

// Greet returns the greeting the service at baseURL has for name.
func Greet(baseURL, name string) (string, error) {
	c := greetv1connect.NewGreetServiceClient(http.DefaultClient, baseURL, connect.WithProtoJSON())
	res, err := c.Greet(context.Background(), connect.NewRequest(&greetv1.GreetRequest{Name: name, Nums: []int32{1, 2}}))
	if err != nil {
		return "", err
	}
	return res.Msg.Greeting, nil
}
