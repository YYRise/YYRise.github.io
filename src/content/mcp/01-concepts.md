# 第 1 课：核心概念与第一个 server

## MCP 解决什么问题

没有 MCP 时，每个 AI 应用要接入每个外部系统，都得单独写一套集成：M 个应用乘以 N 个系统。MCP 定义了一套统一的协议，系统只需要实现一次 server，所有支持 MCP 的应用都能用。

> **比喻**：MCP 之于 AI 应用，类似 USB 之于电脑。设备厂商不用为每个品牌的电脑单独做接口。

## 三个角色

| 角色 | 英文 | 是什么 | 例子 |
|---|---|---|---|
| 宿主 | Host | 用户直接使用的 AI 应用，里面有模型 | Claude Code、Claude Desktop |
| 客户端 | Client | 宿主内部负责连接某一个 server 的组件，一个 client 对一个 server | 宿主帮你管理，通常不用自己写 |
| 服务端 | Server | 对外提供能力的程序 | **你要写的东西** |

下图是三个角色的连接关系：宿主里有多个 client，每个 client 只连一个 server，server 再去连各自的业务后台。

```mermaid
flowchart LR
  U[用户] --> H
  subgraph H["Host 宿主（含模型）"]
    direction TB
    M[模型]
    C1[Client 1]
    C2[Client 2]
    M --- C1
    M --- C2
  end
  C1 <-->|一对一| S1["Server：笔记服务<br/>你要写的"]
  C2 <-->|一对一| S2["Server：其他服务"]
  S1 --> B1[业务后台]
  S2 --> B2[其他系统]
```

一次工具调用的完整路径：

```mermaid
sequenceDiagram
  participant U as 用户
  participant H as Host（含模型）
  participant S as 你的 MCP server
  participant B as 业务后台
  H->>S: tools/list（有哪些工具？）
  S-->>H: 工具名、描述、参数 schema
  U->>H: "我有哪些笔记？"
  Note over H: 模型读工具描述，决定调用 list_notes
  H->>S: tools/call list_notes
  S->>B: 查询
  B-->>S: 数据
  S-->>H: 结果
  H-->>U: 用自然语言回答
```

要点：**决定调用哪个工具、传什么参数的是模型**，它唯一的依据是你写的工具名、描述和参数 schema。这三样东西就是你给模型的"接口文档"。

## 三类能力

| 能力 | 英文 | 谁来触发 | 用途 |
|---|---|---|---|
| 工具 | Tools | 模型 | 执行动作或查询，有参数、有返回值 |
| 资源 | Resources | 应用或用户 | 按 URI 读取的只读数据，比如文件、文档 |
| 提示词 | Prompts | 用户 | 预置的提示词模板，通常以斜杠命令的形式出现 |

绝大多数 server 只需要 Tools，本课程也只讲 Tools。

## 底层：JSON-RPC 2.0

MCP 的消息格式是 JSON-RPC 2.0。一次工具调用在线路上是这样的：

```json
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"hello","arguments":{"name":"Gopher"}}}
```

```json
{"jsonrpc":"2.0","id":3,"result":{"content":[{"type":"text","text":"{\"greeting\":\"Hello, Gopher!\"}"}],"structuredContent":{"greeting":"Hello, Gopher!"}}}
```

平时由 SDK 处理这一层，你不用手写。但调试时能看懂它很有用。

## 两种传输方式

| 传输 | 怎么工作 | 适用场景 |
|---|---|---|
| **stdio** | 宿主把 server 当子进程启动，通过标准输入输出收发消息 | 本地工具、开发调试 |
| **Streamable HTTP** | server 是一个 HTTP 服务，客户端用 POST 发请求 | 远程部署、多用户 |

两种传输的区别在于 server 在哪里、消息走什么通道：

```mermaid
flowchart LR
  subgraph T1["stdio：本地"]
    direction LR
    H1[宿主] -->|启动子进程| P1[Server 进程]
    H1 <-->|标准输入 / 输出| P1
  end
  subgraph T2["Streamable HTTP：远程"]
    direction LR
    H2[宿主里的 client] <-->|"HTTP POST /mcp"| P2["Server 服务<br/>可多副本部署"]
  end
```

先用 stdio 学，第 4 课再换成 HTTP。

## 协议版本

MCP 规范用日期做版本号。目前要知道两代：

- **`2025-11-25` 及更早**：客户端连上后先做一次 `initialize` 握手，协商版本和能力，之后才能发其他请求。连接是有状态的
- **`2026-07-28`**：取消握手，改成**无状态**模型。每个请求自己带上协议版本和客户端能力（放在 `_meta` 里），客户端可以先调 `server/discover` 了解 server。HTTP 传输还新增了 `Mcp-Method`、`Mcp-Name` 等请求头，让网关不用解析请求体就能做路由和限流

Go SDK v1.7.0 起同时支持这两代，会根据对端自动选择，写工具的代码完全一样。差别主要影响第 4 课的部署方式。

同一次工具调用，在两代协议里的请求流程对比。先看有握手的 `2025-11-25`：

```mermaid
sequenceDiagram
  participant C as 客户端
  participant S as Server
  C->>S: initialize（协商版本和能力）
  S-->>C: 确认版本和能力
  C->>S: notifications/initialized
  Note over C,S: 握手完成，连接才可用，服务端要记住这个会话
  C->>S: tools/call
  S-->>C: result
```

再看无握手的 `2026-07-28`，每个请求自带版本和能力：

```mermaid
sequenceDiagram
  participant C as 客户端
  participant S as Server
  opt 可选
    C->>S: server/discover
    S-->>C: server 的能力
  end
  C->>S: tools/call（_meta 里带协议版本和客户端能力）
  S-->>C: result
  Note over C,S: 没有握手，没有会话，任何副本都能处理
```

## 动手：hello 工具

新建项目并引入 SDK：

```bash
mkdir mcp-notes && cd mcp-notes
go mod init mcp-notes
go get github.com/modelcontextprotocol/go-sdk@v1.8.0
```

`cmd/hello/main.go`：

```go
package main

import (
	"context"
	"log"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type helloArgs struct {
	Name string `json:"name" jsonschema:"the person to greet"`
}

type helloResult struct {
	Greeting string `json:"greeting" jsonschema:"the greeting text"`
}

func hello(ctx context.Context, req *mcp.CallToolRequest, args helloArgs) (*mcp.CallToolResult, helloResult, error) {
	return nil, helloResult{Greeting: "Hello, " + args.Name + "!"}, nil
}

func main() {
	server := mcp.NewServer(&mcp.Implementation{Name: "hello-server", Version: "0.1.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "hello",
		Description: "Greet a person by name.",
	}, hello)

	// stdout carries protocol messages, so logs must go to stderr.
	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}
```

逐段看：

- **`helloArgs` / `helloResult`**：工具的输入和输出。SDK 根据这两个 struct 自动生成 JSON Schema：`json` tag 决定字段名，`jsonschema` tag 是给模型看的字段说明
- **处理函数的签名**：`func(ctx, req, 输入) (*mcp.CallToolResult, 输出, error)`。第一个返回值填 `nil` 时，SDK 会用"输出"自动组装结果
- **`mcp.AddTool`**：注册工具。它是泛型函数，从处理函数的类型推导出 schema
- **`server.Run`**：在指定的传输上运行，直到对端断开

> **stdio 的头号坑**：标准输出是协议通道。任何 `fmt.Println` 都会破坏协议，日志必须写到标准错误。`log` 包默认写标准错误，所以是安全的。

## 调试：Inspector

Inspector 是官方的调试界面，可以不经过模型，直接查看和调用工具：

```bash
go build -o bin/hello ./cmd/hello
npx @modelcontextprotocol/inspector ./bin/hello
```

浏览器打开后，在 Tools 页点 List Tools，能看到 `hello` 和 SDK 生成的 schema；填入 name 再点 Run Tool，能看到返回值。

## 接入 Claude Code

```bash
claude mcp add hello -- /绝对路径/mcp-notes/bin/hello
```

然后启动 Claude Code，输入 `/mcp` 确认 server 已连接，再说一句"用 hello 工具跟 Gopher 打个招呼"。

改了代码之后要重新 `go build`，并让客户端重新连接 server。

## 检查问题

1. Host、Client、Server 分别是什么？你要写的是哪一个？
2. 模型根据什么决定调用哪个工具？
3. 为什么 stdio 模式下不能用 `fmt.Println` 打日志？
