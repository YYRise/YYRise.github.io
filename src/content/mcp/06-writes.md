# 第 6 课：写操作要有人把关

只读工具出错，最坏的结果是模型答错了。写工具出错，数据就真的变了。而模型会犯错，也可能被输入里的恶意内容诱导（第 7 课）。所以写操作的设计目标是：**即使模型做了错误的调用，也不会直接造成损失。**

## 按风险分三级

| 级别 | 含义 | AI 能做到哪一步 | 笔记服务里的例子 |
|---|---|---|---|
| 只读 | 不改变任何东西 | 直接执行 | `list_notes`、`get_note` |
| 低风险写 | 可以轻松撤销，影响范围小 | 生成**草稿**，由人确认后生效 | `create_note_draft` |
| 高风险写 | 难以撤销，或影响范围大 | 只能提交**申请**，由人审批并执行 | `request_note_deletion` |

三级风险对应三种处理方式，越往右，AI 能直接做的越少，人把关的环节越靠后端。

```mermaid
flowchart LR
  A["只读<br/>list_notes · get_note<br/>AI 直接执行"] -->|风险升高| B["低风险写<br/>create_note_draft<br/>AI 只生成草稿"]
  B -->|风险升高| C["高风险写<br/>request_note_deletion<br/>AI 只提交申请"]
  B --> HB["人在应用里确认后才生效"]
  C --> HC["人在审批界面批准并执行<br/>AI 够不着"]
```

把自己业务里的每个操作归到这三级里，是设计 MCP server 时最重要的一步。拿不准时归到更高的一级。

这种"人在环路中"（human in the loop）的做法依赖一个前提：**确认和审批发生在 AI 接触不到的地方**，比如你自己的应用界面或管理后台。如果"确认"也是一个 MCP 工具，那它就什么也没拦住。

## 草稿工具

```go
type CreateDraftArgs struct {
	Title          string `json:"title" jsonschema:"note title, at most 100 characters"`
	Body           string `json:"body" jsonschema:"note body in plain text"`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"unique key for this creation; reuse the same key when retrying"`
}

func (h handlers) createDraft(ctx context.Context, req *mcp.CallToolRequest, a CreateDraftArgs) (*mcp.CallToolResult, Note, error) {
	owner, err := ownerOf(ctx, req)
	if err != nil {
		return nil, Note{}, err
	}
	if a.Title == "" || len([]rune(a.Title)) > 100 {
		return nil, Note{}, errors.New("title must be 1-100 characters")
	}
	if a.IdempotencyKey == "" {
		return nil, Note{}, errors.New("idempotency_key is required")
	}
	n, err := h.b.CreateDraft(ctx, owner, a.IdempotencyKey, a.Title, a.Body)
	if err != nil {
		return nil, Note{}, toolError(err)
	}
	return nil, n, nil
}
```

返回的笔记里 `status` 是 `draft`。模型从返回值就能知道这条笔记还没有发布，并如实告诉用户。

## 申请工具

```go
type DeleteRequest struct {
	ID     string `json:"id"`
	NoteID string `json:"note_id"`
	Reason string `json:"reason"`
	Status string `json:"status" jsonschema:"always pending until a human reviews it"`
}

type RequestDeleteArgs struct {
	NoteID         string `json:"note_id" jsonschema:"id of the note to delete"`
	Reason         string `json:"reason" jsonschema:"why the note should be deleted; shown to the human reviewer"`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"unique key for this request; reuse the same key when retrying"`
}
```

这个工具做的事情只是往后台写一条"待审批的删除申请"。`reason` 是必填的，因为审批的人需要知道为什么。

## 名称和描述要说实话

```go
mcp.AddTool(s, &mcp.Tool{
	Name:        "create_note_draft",
	Description: "Create a note as a draft. Drafts are not published until a human publishes them in the app.",
	Annotations: &mcp.ToolAnnotations{DestructiveHint: &no, IdempotentHint: true},
}, h.createDraft)
mcp.AddTool(s, &mcp.Tool{
	Name:        "request_note_deletion",
	Description: "Ask a human to delete a note. This only files a request with status pending; it never deletes anything.",
	Annotations: &mcp.ToolAnnotations{DestructiveHint: &no, IdempotentHint: true},
}, h.requestDelete)
```

工具叫 `request_note_deletion` 而不是 `delete_note`。如果名字是 `delete_note`，模型会告诉用户"已经删除了"，而实际上并没有。**名称和描述必须准确反映工具真正做了什么**，模型对用户说的话就是从这里来的。

`DestructiveHint` 的默认值是 `true`，所以非破坏性的写工具要显式设成 `false`（`no := false`）。

## 高风险能力根本不暴露

回看第 3 课的 `Backend` 接口：里面没有 `DeleteNote`，也没有 `PublishNote`。这比"有这个工具，但加一层检查"可靠得多：

- 检查可能有漏洞，不存在的东西不会
- 评审时只要看一眼接口，就能确认 AI 的能力边界

最理想的情况是后台专门为 MCP 层提供一组受限的接口或一个受限的账号，这样即使 MCP 层的代码有 bug，后台也会拒绝越权的操作。

## 幂等键

网络会超时，模型会重试。没有幂等保护的话，一次"创建草稿"可能变成三条重复的草稿。

做法是让调用方为每一次**意图**生成一个唯一的键，重试时使用同一个键：

```go
func (m *Memory) CreateDraft(_ context.Context, owner, idemKey, title, body string) (Note, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n, ok := m.drafts[owner+"/"+idemKey]; ok {
		return n, nil // same key: return the first result, do not create again
	}
	// ... create the draft, then remember it under the key
	m.drafts[owner+"/"+idemKey] = n
	return n, nil
}
```

要点：

- 键的作用域是"用户 + 键"，不同用户的键互不影响
- 重复的键返回**第一次的结果**，而不是报错。调用方并不知道第一次是否成功，它需要的是结果
- 真实系统里，幂等记录要落库并和业务写入在同一个事务里，还要设置过期时间
- 幂等最终应该由后台保证。MCP 层只负责把键传过去

下图是超时重试时幂等键的作用：第一次的响应丢了，模型用同一个键重试，拿到的是第一次的结果，不会多出一条草稿。

```mermaid
sequenceDiagram
  participant M as 模型
  participant S as MCP server
  participant B as 业务后台
  M->>S: create_note_draft（key = k1）
  S->>B: CreateDraft（owner, k1）
  B-->>S: 草稿 n1 已创建
  S--xM: 响应在网络上超时丢失
  Note over M: 没收到结果，不知道成没成功
  M->>S: 重试 create_note_draft（同一个 key = k1）
  S->>B: CreateDraft（owner, k1）
  B-->>S: 键已存在，返回第一次的 n1
  S-->>M: 草稿 n1
  Note over M,B: 最终只有一条草稿
```

## 完整的闭环

```mermaid
sequenceDiagram
  participant U as 用户
  participant M as 模型
  participant S as MCP server
  participant B as 业务后台
  participant R as 审批人（在应用里）
  U->>M: "把那条重复的笔记删了"
  M->>S: request_note_deletion(note_id, reason, key)
  S->>B: 创建删除申请
  B-->>S: 申请单，status=pending
  S-->>M: status=pending
  M-->>U: "已提交删除申请，等待审批"
  R->>B: 在应用里查看申请并批准
  B->>B: 执行删除，记录审批人
```

## 练习

1. 实现 `request_note_deletion`，确认调用之后笔记仍然存在
2. 用同一个幂等键调用两次 `create_note_draft`，确认只有一条草稿
3. 把你自己业务里的操作列出来，逐个归到三级里，并说明理由

## 检查问题

1. 为什么"确认"这一步不能做成 MCP 工具？
2. 为什么工具要叫 `request_note_deletion` 而不是 `delete_note`？
3. 用重复的幂等键调用时，为什么返回第一次的结果而不是报错？
