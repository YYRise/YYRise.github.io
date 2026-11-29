# 第 4 课：Streamable HTTP 与部署

stdio 只能在用户自己的机器上用。要让团队里的人都能用，或者要接入线上的后台，就得把 server 部署成 HTTP 服务。

## Streamable HTTP 是什么

客户端把每个 JSON-RPC 请求用 HTTP POST 发到同一个地址（惯例是 `/mcp`）。服务端可以用两种方式回复：

- 一个普通的 `application/json` 响应
- 一个 `text/event-stream` 流（SSE），用于在最终结果之前推送进度通知

对于"调用后台、返回结果"这类工具，JSON 响应就够了，也更容易调试。

## 有状态还是无状态

| | 有状态 | 无状态 |
|---|---|---|
| 会话 | 握手后服务端分配 `Mcp-Session-Id`，后续请求都带上它 | 没有会话，每个请求独立 |
| 多副本部署 | 同一会话的请求必须路由到同一个副本（会话粘滞），或者共享会话存储 | 任何副本都能处理任何请求 |
| 服务端主动向客户端发请求 | 可以 | 不可以 |
| 协议版本 | `2025-11-25` 及更早的默认方式 | `2026-07-28` 的唯一方式 |

下图对比两种模式在负载均衡加多副本下的表现。有状态时，会话只存在于某一个副本里：

```mermaid
flowchart LR
  A["会话 A 的请求"] --> LB["负载均衡<br/>必须会话粘滞"]
  B["会话 B 的请求"] --> LB
  LB -->|A 只能去这里| R1["副本 1<br/>持有会话 A"]
  LB -->|B 只能去这里| R2["副本 2<br/>持有会话 B"]
  LB -.->|新副本不认识 A 和 B| R3["副本 3（刚扩容）"]
```

无状态时，每个请求自带全部信息，哪个副本都能处理：

```mermaid
flowchart LR
  A["任意请求"] --> LB["负载均衡<br/>无需特殊配置"]
  LB --> R1[副本 1]
  LB --> R2[副本 2]
  LB --> R3["副本 3（随时扩缩容）"]
```

**结论：新项目直接用无状态。** 它符合协议的发展方向，在 Kubernetes 这类环境里可以随意扩缩容，负载均衡器不需要任何特殊配置。代价是不能用"服务端主动问客户端"的那些功能，而工具型 server 用不到它们。

在 Go SDK 里，`2026-07-28` 版本的请求**只有**在 `Stateless: true` 时才会被接受。

## 代码

```go
mcpHandler := mcp.NewStreamableHTTPHandler(
	func(*http.Request) *mcp.Server { return server },
	&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: 1 << 20},
)
mux := http.NewServeMux()
mux.Handle("/mcp", mcpHandler)
mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

srv := &http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
```

- **`NewStreamableHTTPHandler`** 返回一个标准的 `http.Handler`，可以和任何路由、中间件组合。第一个参数是"为这个请求选哪个 server"的函数，一般直接返回同一个
- **`Stateless: true`**：无状态模式
- **`JSONResponse: true`**：用 JSON 而不是 SSE 回复
- **`MaxRequestBodyBytes`**：限制请求体大小，超过则返回 413。对外暴露的服务必须设置
- **`/healthz`**：给负载均衡器和 Kubernetes 探针用。它不走 MCP，也不需要鉴权

SDK 默认开启了 DNS 重绑定防护：从本机地址进来、但 `Host` 头不是本机的请求会被拒绝。不要关掉它。

## 优雅退出

发版时，正在执行的工具调用应该跑完，而不是被直接切断：

```go
ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
defer stop()

go func() {
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	srv.Shutdown(shutdown)
}()
if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
	log.Error("server stopped", "err", err)
}
```

`srv.Shutdown` 会停止接收新连接，并等待进行中的请求结束，最多等 15 秒。

## 同一个二进制支持两种传输

开发时用 stdio 更方便，所以保留它，用一个命令行参数切换：

```go
addr := flag.String("http", "", "listen address for Streamable HTTP, e.g. :8080; empty means stdio")
flag.Parse()

if *addr == "" {
	server.Run(ctx, &mcp.StdioTransport{})
	return
}
// ... HTTP setup as above
```

工具的代码完全不用改，这正是把传输和业务分开的好处。

## 用 curl 验证

```bash
go build -o bin/notes ./cmd/notes
./bin/notes -http 127.0.0.1:8080
```

另开一个终端：

```bash
curl -s http://127.0.0.1:8080/mcp \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_notes","arguments":{}}}'
```

无状态模式下不需要先握手，直接调用工具就行。（此时还没加鉴权，`list_notes` 会因为不知道调用者是谁而返回错误，这是预期行为，下一课解决。）

`Accept` 头必须同时包含 `application/json` 和 `text/event-stream`，这是协议的要求。

## 容器化

```dockerfile
FROM golang:1.24 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /notes ./cmd/notes

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /notes /notes
EXPOSE 8080
ENTRYPOINT ["/notes", "-http", ":8080"]
```

部署时的注意事项：

- **必须走 HTTPS**。TLS 通常由前面的负载均衡器或网关终止
- 探针指向 `/healthz`
- 容器的终止宽限期要大于代码里的 15 秒
- 日志写标准错误，用结构化格式（`slog.NewJSONHandler`）

## 接入 Claude Code

```bash
claude mcp add --transport http notes https://你的域名/mcp
```

## 练习

1. 本地启动两个实例（不同端口），交替向它们发请求，确认无状态模式下结果一致
2. 发一个超过 1 MB 的请求体，确认返回 413
3. 在一个工具里 `time.Sleep(5 * time.Second)`，调用期间给进程发 SIGTERM，确认调用正常返回

## 检查问题

1. 为什么无状态模式适合多副本部署？
2. 无状态模式放弃了什么能力？你的工具需要它吗？
3. `/healthz` 为什么不放在鉴权后面？
