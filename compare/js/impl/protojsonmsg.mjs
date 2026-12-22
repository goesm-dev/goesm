// @bufbuild/protobuf's version of ../../protojsonmsg/protojsonmsg.go.
import { fromJsonString, toJsonString } from "@bufbuild/protobuf";
import { ListTasksResponseSchema } from "../gen/task/v1/task_pb.js";

export function Decode(s) {
  const res = fromJsonString(ListTasksResponseSchema, s);
  const sum = { count: 0, done: 0, first: "", tags: 0, due: "" };
  let due = 0n;
  for (const t of res.tasks) {
    if (sum.count === 0) sum.first = t.title;
    sum.count++;
    if (t.done) sum.done++;
    sum.tags += t.tags.length;
    if (t.dueUnix > due) due = t.dueUnix;
  }
  sum.due = due.toString();
  return sum;
}

export function Complete(s) {
  const res = fromJsonString(ListTasksResponseSchema, s);
  for (const t of res.tasks) {
    t.done = true;
    t.tags.push("done");
  }
  return toJsonString(ListTasksResponseSchema, res);
}
