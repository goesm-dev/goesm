// Package protojsonmsg encodes and decodes protobuf messages as JSON with
// the generated types and protojson, as a Connect client or server does for
// each call in the JSON encoding. js/impl/protojsonmsg.mjs does the same
// with @bufbuild/protobuf.
package protojsonmsg

import (
	"strconv"

	taskv1 "example.com/compare/gen/task/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

// Summary is what Decode returns about a list of tasks.
type Summary struct {
	Count int    `json:"count"`
	Done  int    `json:"done"`
	First string `json:"first"`
	Tags  int    `json:"tags"`
	Due   string `json:"due"`
}

// Decode decodes the JSON of a ListTasksResponse and summarizes its tasks.
func Decode(s string) (Summary, error) {
	var res taskv1.ListTasksResponse
	if err := protojson.Unmarshal([]byte(s), &res); err != nil {
		return Summary{}, err
	}
	var sum Summary
	var due int64
	for _, t := range res.Tasks {
		if sum.Count == 0 {
			sum.First = t.Title
		}
		sum.Count++
		if t.Done {
			sum.Done++
		}
		sum.Tags += len(t.Tags)
		due = max(due, t.DueUnix)
	}
	sum.Due = strconv.FormatInt(due, 10)
	return sum, nil
}

// Complete decodes the JSON of a ListTasksResponse, marks every task done
// with the tag "done" and encodes it again.
func Complete(s string) (string, error) {
	var res taskv1.ListTasksResponse
	if err := protojson.Unmarshal([]byte(s), &res); err != nil {
		return "", err
	}
	for _, t := range res.Tasks {
		t.Done = true
		t.Tags = append(t.Tags, "done")
	}
	b, err := protojson.Marshal(&res)
	return string(b), err
}
