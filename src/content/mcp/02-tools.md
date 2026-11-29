# 第 2 课：深入 Tools

工具的质量几乎完全取决于三件事：**schema 怎么定义、出错时返回什么、描述怎么写**。这一课用 `list_notes` 和 `get_note` 把三件事讲清楚。

## 用 struct 定义 schema

```go
type ListNotesArgs struct {
	Cursor string `json:"cursor,omitempty" jsonschema:"opaque cursor from a previous call; omit for the first page"`
	Limit  int    `json:"limit,omitempty" jsonschema:"page size, 1-50, default 20"`
}

type NoteSummary struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

type ListNotesResult struct {
	Notes      []NoteSummary `json:"notes"`
	Total      int           `json:"total"`
	NextCursor string        `json:"next_cursor,omitempty" jsonschema:"pass this as cursor to get the next page; absent on the last page"`
}
```

SDK 的推导规则：

- `json` tag 里的名字就是参数名
- 带 `omitempty` 的字段是**可选**参数，不带的是**必填**参数
- `jsonschema` tag 的内容成为字段的 `description`
- 生成的 schema 带 `additionalProperties: false`，模型传了没定义的参数会被拒绝

在 Inspector 里点 List Tools 可以看到最终生成的 schema，写完工具后务必看一眼。

**输出也要定义类型**。有了输出 schema，结果会同时以两种形式返回：`structuredContent`（结构化 JSON，供程序使用）和 `content`（同一份 JSON 的文本，供模型阅读）。

## 两类错误

这是 MCP 里最容易混淆的地方。

| | 工具执行错误 | 协议错误 |
|---|---|---|
| 含义 | 工具被正确调用了，但执行失败 | 请求本身有问题 |
| 例子 | 笔记不存在、后台超时、参数值不合法 | 工具名不存在、JSON 格式错误 |
| 线路上的形式 | 正常的 `result`，其中 `isError: true` | JSON-RPC 的 `error` |
| 模型能看到吗 | **能**，并且可以据此调整后重试 | 通常不能，由宿主处理 |

用 `mcp.AddTool` 注册的工具，**处理函数返回的 `error` 会被 SDK 自动转成 `isError: true` 的结果**，错误信息就是模型看到的文本。参数不符合 schema（比如该传字符串却传了数字）时，SDK 也会返回 `isError: true` 的结果，不会进入你的处理函数。

下图把一次 `tools/call` 可能的几种结局画在一起，看它们分别变成 `isError` 结果还是 JSON-RPC 错误：

```mermaid
flowchart TD
  R[收到 tools/call] --> N{工具名存在吗}
  N -->|否| E1["JSON-RPC error<br/>协议错误"]
  N -->|是| V{参数符合 schema 吗}
  V -->|否| E2["正常 result，isError 为 true<br/>不会进入处理函数"]
  V -->|是| H[运行处理函数]
  H --> Q{处理函数返回 error 吗}
  Q -->|是| E3["正常 result，isError 为 true<br/>错误信息就是模型看到的文本"]
  Q -->|否| OK["正常 result<br/>structuredContent + content"]
  classDef proto stroke:#d1242f,stroke-width:2px
  classDef tool stroke:#bf8700,stroke-width:2px
  classDef good stroke:#1a7f37,stroke-width:2px
  class E1 proto
  class E2,E3 tool
  class OK good
```

所以错误信息是**写给模型看的**。对比两种写法：

```go
// Bad: the model learns nothing it can act on.
return nil, Note{}, errors.New("not found")

// Good: says what went wrong and what to do next.
return nil, Note{}, errors.New("note not found: call list_notes to see valid ids")
```

好的错误信息要回答两个问题：出了什么问题，下一步该怎么办（换参数重试、换一个工具，还是放弃并告诉用户）。

## 完整的 list_notes

```go
func (h handlers) listNotes(ctx context.Context, req *mcp.CallToolRequest, a ListNotesArgs) (*mcp.CallToolResult, ListNotesResult, error) {
	owner, err := ownerOf(ctx, req)
	if err != nil {
		return nil, ListNotesResult{}, err
	}
	if a.Limit == 0 {
		a.Limit = 20
	}
	if a.Limit < 1 || a.Limit > 50 {
		return nil, ListNotesResult{}, fmt.Errorf("limit must be between 1 and 50, got %d", a.Limit)
	}
	offset := 0
	if a.Cursor != "" {
		if offset, err = strconv.Atoi(a.Cursor); err != nil || offset < 0 {
			return nil, ListNotesResult{}, errors.New("invalid cursor: pass next_cursor from the previous list_notes result unchanged")
		}
	}
	notes, total, err := h.b.ListNotes(ctx, owner, offset, a.Limit)
	if err != nil {
		return nil, ListNotesResult{}, toolError(err)
	}
	out := ListNotesResult{Notes: make([]NoteSummary, 0, len(notes)), Total: total}
	for _, n := range notes {
		out.Notes = append(out.Notes, NoteSummary{ID: n.ID, Title: n.Title, Status: n.Status})
	}
	if next := offset + len(notes); next < total {
		out.NextCursor = strconv.Itoa(next)
	}
	return nil, out, nil
}
```

`ownerOf`（调用者是谁）在第 5 课讲，`h.b`（业务后台）和 `toolError` 在第 3 课讲。这里先看三个设计点。

### 列表必须分页

工具的返回值会原样进入模型的上下文。一次返回几千条记录，既浪费上下文，也会让模型抓不住重点。所以：

- 给 `limit` 设上限，并设一个合理的默认值
- 返回 `total`，让模型知道还有多少
- 用游标翻页。游标对模型应当是**不透明**的：只告诉它"原样传回来"，不要让它自己计算

### 列表只返回摘要

`list_notes` 只返回 id、标题和状态，正文要用 `get_note` 单独读取。原则是：**每个工具只返回完成下一步决策所需的最少信息**。

### 空列表不是 null

注意 `make([]NoteSummary, 0, ...)`。Go 里 nil 切片序列化成 `null`，会违反输出 schema 里"`notes` 是数组"的约定。

## 工具的名称和描述

```go
mcp.AddTool(s, &mcp.Tool{
	Name:        "list_notes",
	Description: "List the caller's notes (id, title, status), newest id last. Returns one page; follow next_cursor for more. Use get_note to read a body.",
	Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
}, h.listNotes)
```

- **名称**：`动词_名词`，全小写下划线。同一个 server 里保持一致的动词（`list_` / `get_` / `create_`）
- **描述**：写清楚它返回什么、有什么限制、和相邻工具是什么关系。上面的描述直接告诉模型"要读正文请用 `get_note`"，省掉一次试错
- **Annotations**：给宿主的提示。`ReadOnlyHint: true` 表示不修改任何东西，宿主可以据此决定是否需要用户确认。它只是提示，**不是安全机制**，真正的限制必须在 server 里实现

工具数量也要克制。工具越多，模型选错的概率越高。宁可提供 5 个边界清晰的工具，也不要把后台的 50 个接口一一对应地暴露出来。

## 练习

1. 实现 `get_note`：输入 id，返回完整的笔记
2. 在 Claude Code 里问"我的第 100 条笔记是什么"，观察模型拿到 `note not found` 之后做了什么
3. 把错误信息改成只有 `not found`，再问一次，对比模型的行为

## 检查问题

1. 处理函数返回 `error` 之后，模型会看到什么？
2. 为什么列表工具要分页，而且只返回摘要？
3. `ReadOnlyHint: true` 能阻止一个工具修改数据吗？
