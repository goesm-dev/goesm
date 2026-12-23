// Package rpcserver answers a Connect service with connect-go and the
// generated protobuf types, as a Worker does with connect-es: unary calls in
// the Connect protocol, binary or JSON, behind net/http's ServeMux.
// js/impl/rpcserver.mjs is the same with connect-es.
package rpcserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"connectrpc.com/connect"
	taskv1 "example.com/compare/gen/task/v1"
	"example.com/compare/gen/task/v1/taskv1connect"
)

var kinds = []string{"docs", "tests", "release notes", "benchmarks"}

type server struct{}

func (server) ListTasks(_ context.Context, req *connect.Request[taskv1.ListTasksRequest]) (*connect.Response[taskv1.ListTasksResponse], error) {
	if req.Msg.Owner == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("owner is required"))
	}
	res := &taskv1.ListTasksResponse{}
	for i := range int(req.Msg.Limit) {
		res.Tasks = append(res.Tasks, &taskv1.Task{
			Id:      fmt.Sprintf("%s-task-%d", req.Msg.Owner, i),
			Title:   "Task for " + req.Msg.Owner + ": write the " + kinds[i%4],
			Done:    i%3 == 0,
			DueUnix: 1790000000 + int64(i)*86400,
			Tags:    []string{"go", "esm", "ts"}[:i%4],
		})
	}
	return connect.NewResponse(res), nil
}

// Handler returns the service, which JavaScript gets as a fetch handler.
func Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle(taskv1connect.NewTaskServiceHandler(server{}))
	return mux
}
