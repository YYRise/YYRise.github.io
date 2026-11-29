# 第 5 课：鉴权、身份与审计

远程 server 要回答三个问题：**你是谁**（鉴权）、**你能看到什么**（权限）、**你做过什么**（审计）。

## 身份从哪里来

一条原则贯穿这一课：**调用者的身份只能来自传输层的凭证，绝不能来自工具参数。**

如果 `list_notes` 有一个 `user_id` 参数，模型就能填任何人的 id。而模型的输入里可能混有不可信的内容（第 7 课），所以凡是模型能填的东西，都不能用来决定权限。

## HTTP：Bearer token 中间件

SDK 的 `auth` 包提供了现成的中间件。你只需要提供一个验证函数：

```go
import "github.com/modelcontextprotocol/go-sdk/auth"

verify := func(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
	user, ok := apiKeys[token]
	if !ok || token == "" {
		return nil, auth.ErrInvalidToken
	}
	return &auth.TokenInfo{UserID: user, Expiration: time.Now().Add(time.Hour)}, nil
}

mux.Handle("/mcp", auth.RequireBearerToken(verify, nil)(mcpHandler))
```

- 客户端在请求头里带 `Authorization: Bearer <token>`
- 验证失败时返回 `auth.ErrInvalidToken`，中间件会回复 401
- 验证成功时返回 `TokenInfo`，其中 `UserID` 是这个 token 对应的用户
- `Expiration` 必须填，中间件默认拒绝没有过期时间的 token

例子里用一个 map 存 API key，只是为了演示。实际项目里，验证函数应该去校验 JWT 的签名，或者向你的账号系统查询。

**从 API key 开始，需要时再上 OAuth。** MCP 规范为面向公众的 server 定义了基于 OAuth 2.1 的授权流程，SDK 也支持。但对于内部服务，API key 或公司已有的 JWT 更简单，也足够安全。

## 在工具里拿到身份

中间件验证通过后，SDK 会把 `TokenInfo` 放进每个请求的 `req.Extra`：

```go
func ownerOf(ctx context.Context, req *mcp.CallToolRequest) (string, error) {
	if req.Extra != nil && req.Extra.TokenInfo != nil && req.Extra.TokenInfo.UserID != "" {
		return req.Extra.TokenInfo.UserID, nil // HTTP: set by the bearer-token middleware
	}
	if o, ok := ctx.Value(ownerKey{}).(string); ok && o != "" {
		return o, nil // stdio and tests: set by the process that starts the server
	}
	return "", errors.New("no authenticated caller")
}
```

每个工具的第一件事就是调用它：

```go
owner, err := ownerOf(ctx, req)
if err != nil {
	return nil, Note{}, err
}
n, err := h.b.GetNote(ctx, owner, a.ID)
```

第二个分支是给 stdio 和测试用的。stdio 模式下 server 是用户自己启动的本地进程，没有 HTTP 请求，身份由启动它的进程决定：

```go
server.Run(notes.WithOwner(ctx, "alice"), &mcp.StdioTransport{})
```

拿不到身份时一律报错，**不要有"默认用户"**。

下图是身份在一次 HTTP 调用里的流动路径。注意工具参数是模型填的，不参与身份判断；审计中间件包在工具处理函数外面。

```mermaid
flowchart LR
  C[客户端] -->|"Authorization: Bearer token"| A["鉴权中间件<br/>verify 校验 token"]
  A -->|"TokenInfo（含 UserID）"| X["SDK 放进 req.Extra"]
  X --> H
  subgraph AU["审计中间件：记录谁、哪个工具、结果如何"]
    direction LR
    H["工具处理函数<br/>ownerOf 取出 owner"] -->|每次都带 owner| B[业务后台]
  end
  P["工具参数<br/>模型填的"] -.->|不能决定身份| H
```

## 权限：复用后台的

MCP 层把确认过的 `owner` 传给后台，由后台决定这个用户能看到什么。不要在 MCP 层另建一套权限规则，两套规则迟早会不一致。

一个细节：用户访问别人的笔记时，返回"找不到"，而不是"没有权限"。后者等于告诉对方这个 id 确实存在。

## 审计日志

审计要回答：谁、在什么时候、调用了哪个工具、结果如何。用 SDK 的中间件可以一次覆盖所有工具，不用在每个工具里重复写：

```go
// audit logs every tool call with who called it and how it ended.
func audit(log *slog.Logger) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			call, ok := req.(*mcp.CallToolRequest)
			if !ok {
				return next(ctx, method, req)
			}
			start := time.Now()
			res, err := next(ctx, method, req)
			owner, _ := ownerOf(ctx, call)
			outcome := "ok"
			if r, ok := res.(*mcp.CallToolResult); err != nil || (ok && r.IsError) {
				outcome = "error"
			}
			log.Info("tool call", "actor_type", "agent", "owner", owner, "tool", call.Params.Name,
				"args_bytes", len(call.Params.Arguments), "outcome", outcome, "ms", time.Since(start).Milliseconds())
			return res, err
		}
	}
}

s.AddReceivingMiddleware(audit(log))
```

- **`mcp.Middleware`** 包住 server 收到的每一个请求。这里只关心工具调用，其他请求直接放行
- **`actor_type=agent`**：标明这次操作是 AI 代用户发起的。将来排查问题时，能把它和用户亲手做的操作区分开
- **`outcome`** 要同时看 `err` 和 `IsError`，因为工具执行失败是以正常结果的形式返回的（第 2 课）
- **参数只记大小，不记内容**。参数里可能有用户的隐私或敏感数据。如果确实需要记录，就只记录经过挑选的字段

实际输出：

```json
{"time":"...","level":"INFO","msg":"tool call","actor_type":"agent","owner":"alice","tool":"list_notes","args_bytes":2,"outcome":"ok","ms":0}
```

写操作除了在 MCP 层记日志，还应该让后台在自己的审计表里也标记操作来源。MCP 层的日志可能丢失，后台的记录才是事实来源。

## 用 curl 验证

```bash
NOTES_API_KEY=dev-key ./bin/notes -http 127.0.0.1:8080
```

```bash
# No token: 401
curl -s -o /dev/null -w '%{http_code}\n' -X POST http://127.0.0.1:8080/mcp -d '{}'

# With token: the caller's notes
curl -s http://127.0.0.1:8080/mcp \
  -H 'Authorization: Bearer dev-key' \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_notes","arguments":{}}}'
```

接入 Claude Code 时带上请求头：

```bash
claude mcp add --transport http notes https://你的域名/mcp --header "Authorization: Bearer <token>"
```

## 练习

1. 加第二个用户和 API key，确认两人互相看不到对方的笔记
2. 把验证函数换成校验 HS256 签名的 JWT，从 `sub` 取用户 id、从 `exp` 取过期时间
3. 给审计日志加一个请求 id，让同一次调用在 MCP 层和后台的日志能对上

## 检查问题

1. 为什么不能用工具参数来传用户 id？
2. stdio 模式下身份从哪里来？
3. 审计中间件为什么要同时检查 `err` 和 `IsError`？
