// connect-es's version of ../../rpcserver/rpcserver.go.
import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, createConnectRouter } from "@connectrpc/connect";
import { universalServerRequestFromFetch, universalServerResponseToFetch } from "@connectrpc/connect/protocol";
import { ListTasksResponseSchema, TaskService } from "../gen/task/v1/task_pb.js";

const kinds = ["docs", "tests", "release notes", "benchmarks"];

function listTasks(req) {
  if (req.owner === "") throw new ConnectError("owner is required", Code.InvalidArgument);
  const tasks = [];
  for (let i = 0; i < req.limit; i++) {
    tasks.push({
      id: `${req.owner}-task-${i}`,
      title: `Task for ${req.owner}: write the ${kinds[i % 4]}`,
      done: i % 3 === 0,
      dueUnix: 1790000000n + BigInt(i) * 86400n,
      tags: ["go", "esm", "ts"].slice(0, i % 4),
    });
  }
  return create(ListTasksResponseSchema, { tasks });
}

export function Handler() {
  const router = createConnectRouter().service(TaskService, { listTasks });
  const handlers = new Map(router.handlers.map((h) => [h.requestPath, h]));
  return async (req) => {
    const handler = handlers.get(new URL(req.url).pathname);
    if (!handler) return new Response("404 page not found\n", { status: 404 });
    return universalServerResponseToFetch(await handler(universalServerRequestFromFetch(req, {})));
  };
}
