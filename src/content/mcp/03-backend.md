# 第 3 课：对接业务后台

MCP server 应该是一层**薄薄的适配层**：校验参数、确认身份、调用后台、把结果翻译成模型好理解的形式。业务规则留在后台，不要在 MCP 层重新实现一遍，更不要绕过后台直接读写数据库。

这样做的原因：后台已有的权限检查、数据校验和审计会自动生效；后台改了规则，MCP 层不用跟着改。

## 用接口隔开

```go
type Note struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	Status string `json:"status" jsonschema:"draft or published"`
}

var ErrNotFound = errors.New("note not found")

// Backend is everything the MCP layer needs from the business system.
type Backend interface {
	ListNotes(ctx context.Context, owner string, offset, limit int) (notes []Note, total int, err error)
	GetNote(ctx context.Context, owner, id string) (Note, error)
	CreateDraft(ctx context.Context, owner, idemKey, title, body string) (Note, error)
	RequestDelete(ctx context.Context, owner, idemKey, noteID, reason string) (DeleteRequest, error)
}
```

三个设计点：

- **接口由使用方定义**。`Backend` 只列出 MCP 层用得到的方法，而不是后台的全部接口。这个列表本身就是"AI 能做什么"的清单，评审时一目了然
- **每个方法都带 `owner`**。调用者身份由 MCP 层确认后显式传入，后台据此过滤数据。不存在"不带身份的查询"
- **接口里没有 `DeleteNote` 和 `PublishNote`**。MCP 层根本拿不到这两个能力，也就不可能被诱导去调用。第 6 课会展开讲

下图是适配层的结构：工具处理函数只能通过 `Backend` 接口接触后台，接口里没有的能力，MCP 层就根本用不了。

```mermaid
flowchart LR
  subgraph MCP["MCP 层（薄适配）"]
    T["工具处理函数<br/>list_notes · get_note<br/>create_note_draft<br/>request_note_deletion"] --> I{{"Backend 接口<br/>只有 4 个方法"}}
  end
  I --> Mem["Memory<br/>内存实现：测试和本地"]
  I --> Ht["HTTPBackend<br/>真实实现"]
  Ht --> BE[业务后台]
  I -.-|"接口里没有"| X["DeleteNote · PublishNote<br/>后台有的高风险能力，MCP 层拿不到"]
```

处理函数通过一个小 struct 拿到后台：

```go
type handlers struct{ b Backend }
```

## 两个实现

**内存实现**用于测试和本地开发：

```go
// Memory is an in-memory Backend for tests and local runs.
type Memory struct {
	mu    sync.Mutex
	notes map[string]map[string]Note // owner -> id -> note
	// ...
}

func (m *Memory) GetNote(_ context.Context, owner, id string) (Note, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.notes[owner][id]
	if !ok {
		return Note{}, ErrNotFound
	}
	return n, nil
}
```

**真实实现**调用后台的 API。后台提供 gRPC 就用生成的客户端，提供 HTTP 就写一个 HTTP 客户端，对 MCP 层来说没有区别。一个 HTTP 版本的骨架：

```go
type HTTPBackend struct {
	base string
	http *http.Client // set Timeout; never use http.DefaultClient
}

func (b *HTTPBackend) GetNote(ctx context.Context, owner, id string) (Note, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.base+"/notes/"+url.PathEscape(id), nil)
	if err != nil {
		return Note{}, err
	}
	req.Header.Set("X-On-Behalf-Of", owner)
	resp, err := b.http.Do(req)
	if err != nil {
		return Note{}, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		var n Note
		return n, json.NewDecoder(resp.Body).Decode(&n)
	case http.StatusNotFound:
		return Note{}, ErrNotFound
	}
	return Note{}, fmt.Errorf("backend GET note: status %d", resp.StatusCode)
}
```

注意 `ErrNotFound`：两个实现把各自的"找不到"都翻译成同一个哨兵错误，上层只需要判断它。

## 超时与重试

- **超时**：每次后台调用都要有超时。用处理函数收到的 `ctx` 派生，客户端取消请求时后台调用也会随之取消
- **重试**：只对幂等的读操作做有限次重试。写操作不要在 MCP 层自动重试，除非带了幂等键（第 6 课）。模型自己也会重试，两层重试叠加很容易放大故障

## 错误映射

后台返回的错误不能原样丢给模型，原因有两个：模型看不懂内部错误码；内部细节（SQL、堆栈、内网地址）不应该泄露出去。

```go
// toolError turns backend errors into messages the model can act on.
func toolError(err error) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return errors.New("note not found: call list_notes to see valid ids")
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("the notes service timed out: try again once")
	}
	return errors.New("the notes service failed: do not retry, report this to the user")
}
```

规则：

- 已知的业务错误：翻译成"发生了什么 + 接下来怎么办"
- 未知错误：给一句通用的话，并明确告诉模型不要重试。**原始错误写进日志**，不要返回

## 练习

1. 写出 `Memory` 的 `ListNotes`，注意排序要稳定，否则翻页会漏数据或重复
2. 用 `httptest.NewServer` 模拟一个后台，为 `HTTPBackend.GetNote` 写测试，覆盖 200、404 和 500
3. 列出你自己业务后台的接口，圈出哪些该进 `Backend`、哪些不该

## 检查问题

1. 为什么 MCP 层不应该直接连数据库？
2. `Backend` 接口里故意不放 `DeleteNote`，这带来什么好处？
3. 后台返回了一个没见过的错误，应该给模型返回什么？原始错误去哪里？
