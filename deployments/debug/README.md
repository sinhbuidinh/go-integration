# Debug the API

From the repository root, start the API with the debugging override.

```sh
docker compose -f docker-compose.yml -f docker-compose.debug.yml up -d --build
docker compose logs -f api
```

Air rebuilds the API with optimizations and inlining disabled, then starts the binary under Delve. Delve listens on port 2345 in the container. Compose publishes it only on `127.0.0.1:2345`. Air restarts Delve after a source edit, so reconnect the debugger after rebuilding.

Use this launch configuration in VS Code with the Go extension. See the [Go extension debugging guide](https://github.com/golang/vscode-go/blob/master/docs/debugging.md).

```json
{
  "name": "Attach to API",
  "type": "go",
  "request": "attach",
  "mode": "remote",
  "debugAdapter": "legacy",
  "host": "127.0.0.1",
  "port": 2345,
  "substitutePath": [
    { "from": "${workspaceFolder}", "to": "/workspace" }
  ]
}
```

In GoLand, create a **Go Remote** configuration with host `127.0.0.1` and port `2345`. Open the repository root as your project. Set a breakpoint in the health handler and request `/healthz` to exercise the attachment.

The override also runs the worker under Delve. Duplicate the attach configuration with port 2346 and set a breakpoint in internal/worker/events.go at process. Send a signed webhook to trigger it.

Restore normal services with `docker compose up -d --force-recreate --no-deps api worker`.
