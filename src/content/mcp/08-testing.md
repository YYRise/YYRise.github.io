# 第 8 课：测试

MCP server 的测试分三层，从快到慢：

| 层 | 测什么 | 怎么测 |
|---|---|---|
| 后台客户端 | 请求拼得对不对、错误映射对不对 | `httptest.NewServer` 模拟后台 |
| 工具（端到端） | schema、校验、权限、返回值 | 内存传输 + 内存后台 |
| 真实模型 | 模型会不会正确地选择和使用工具 | 在客户端里手动试，或写评测脚本 |

第二层最有价值：它经过完整的协议栈，但全部在一个进程里，毫秒级完成。

## 内存传输

SDK 提供了一对在内存里互相连接的传输，不需要子进程，也不需要端口：

```go
// connect starts the server in-process and returns a connected client session.
func connect(t *testing.T, b Backend) *mcp.ClientSession {
	t.Helper()
	ctx := WithOwner(context.Background(), "alice")
	server := NewServer(b, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ct, st := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}
```

- `NewInMemoryTransports` 返回一对传输，一端给 server，一端给 client
- 必须**先连 server，再连 client**，因为 client 一连上就会发请求
- `WithOwner` 把测试用户放进上下文，对应第 5 课 `ownerOf` 的第二个分支

下图是 `connect` 辅助函数接好的线：整条协议栈都在一个进程里，没有子进程也没有端口。

```mermaid
flowchart LR
  subgraph PROC["同一个测试进程"]
    direction LR
    T[测试代码] --> CS["client 会话<br/>ClientSession"]
    CS <-->|"一对内存传输<br/>ct 和 st"| SS["server<br/>schema 校验 · 处理函数"]
    SS --> MEM["内存后台<br/>Memory"]
  end
  O["WithOwner 放进 ctx<br/>提供测试用户身份"] -.-> SS
```

再加一个调用工具并解析结果的辅助函数：

```go
func call[T any](t *testing.T, cs *mcp.ClientSession, name string, args any) (T, *mcp.CallToolResult) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error: %v", name, err)
	}
	var out T
	if !res.IsError {
		raw, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
	}
	return out, res
}
```

它把两类错误分开处理：协议错误直接让测试失败；工具执行错误通过 `res.IsError` 交给测试自己断言。

## 该测什么

**正常路径和分页**

```go
func TestListPagination(t *testing.T) {
	b := NewMemory()
	for _, id := range []string{"a", "b", "c"} {
		b.Seed("alice", Note{ID: id, Title: "note " + id, Status: "published"})
	}
	b.Seed("bob", Note{ID: "z", Title: "bob's", Status: "published"})
	cs := connect(t, b)

	p1, _ := call[ListNotesResult](t, cs, "list_notes", map[string]any{"limit": 2})
	if len(p1.Notes) != 2 || p1.Total != 3 || p1.NextCursor == "" {
		t.Fatalf("page 1 = %+v", p1)
	}
	p2, _ := call[ListNotesResult](t, cs, "list_notes", map[string]any{"limit": 2, "cursor": p1.NextCursor})
	if len(p2.Notes) != 1 || p2.NextCursor != "" {
		t.Fatalf("page 2 = %+v", p2)
	}
}
```

这个测试顺带验证了数据隔离：bob 的笔记没有出现在 alice 的结果里（`Total` 是 3 而不是 4）。

**错误信息对模型有用**

```go
func TestToolErrorIsVisibleToModel(t *testing.T) {
	cs := connect(t, NewMemory())
	_, res := call[Note](t, cs, "get_note", map[string]any{"id": "nope"})
	if !res.IsError {
		t.Fatal("want IsError result")
	}
	if text := res.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, "list_notes") {
		t.Fatalf("error should tell the model what to do next, got %q", text)
	}
}
```

断言的不只是"出错了"，还有"错误信息里指出了下一步"。

**幂等**

```go
func TestCreateDraftIsIdempotent(t *testing.T) {
	cs := connect(t, NewMemory())
	args := map[string]any{"title": "t", "body": "b", "idempotency_key": "k1"}
	n1, _ := call[Note](t, cs, "create_note_draft", args)
	n2, _ := call[Note](t, cs, "create_note_draft", args)
	if n1.ID == "" || n1.ID != n2.ID || n1.Status != "draft" {
		t.Fatalf("n1=%+v n2=%+v", n1, n2)
	}
}
```

**安全属性**：见第 7 课的两个测试。

运行：

```bash
go test -race ./...
```

## 测试后台出故障的情况

内存后台只会成功。要测超时和未知错误，写一个可以注入错误的包装：

```go
type failing struct {
	Backend
	err error
}

func (f failing) GetNote(context.Context, string, string) (Note, error) { return Note{}, f.err }
```

嵌入 `Backend` 接口后只需要覆盖想让它出错的方法。用它验证：后台返回未知错误时，模型看到的是那句通用的话，而不是原始错误。

## 和真实模型一起测

自动化测试能保证工具"做得对"，但保证不了模型"用得对"。每加一个工具，都在客户端里试几种问法：

- 直接的："列出我的笔记"
- 间接的："我上周记过关于预算的东西吗？"（模型需要自己决定先列表、再读取）
- 有歧义的："把那条笔记删了"（哪条？模型应该先确认，或者先去查）
- 做不到的："把这条笔记发布出去"（没有这个工具，模型应该如实说明）

观察模型选了哪个工具、参数填得对不对、拿到错误后怎么反应。发现模型总是用错时，**先改工具的描述和错误信息**，这通常比改代码有效。

把这些问法和期望的行为记下来，改了描述之后重新过一遍，这就是一份最简单的评测集。

## 接入 CI

```yaml
# .github/workflows/test.yml
name: test
on: [push, pull_request]
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version-file: go.mod
      - run: go vet ./...
      - run: go test -race ./...
```

## 练习

1. 用 `failing` 包装为"后台超时"写一个测试
2. 为 `limit` 的边界值（0、1、50、51、负数）写一个表驱动测试
3. 为你的 server 写下 10 个问法和期望的工具调用，作为手动评测集

## 检查问题

1. 用内存传输测试，相比启动子进程有什么好处？
2. 为什么要先连 server、再连 client？
3. 模型总是选错工具时，应该先改什么？
