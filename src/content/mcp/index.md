# MCP 入门课程

MCP（Model Context Protocol，模型上下文协议）是 AI 应用和外部系统之间的一套开放协议。你把自己的服务包装成一个 **MCP server**，Claude Code、Claude Desktop、各种 IDE 插件这类 AI 应用就能发现并调用它提供的工具。

这套课程面向**没做过 MCP、但熟悉 Go 后端开发**的工程师。学完后你能独立写出一个可以部署到线上、带鉴权和审计、写操作有人把关的 MCP 服务。

## 课程安排

| 课 | 主题 | 产出 |
|---|---|---|
| [第 1 课](01-concepts.md) | 核心概念与第一个 server | 一个 `hello` 工具，能在 Inspector 和 Claude Code 里调用 |
| [第 2 课](02-tools.md) | 深入 Tools | 带分页的 `list_notes`，以及模型看得懂的错误信息 |
| [第 3 课](03-backend.md) | 对接业务后台 | `Backend` 接口、内存实现、错误映射 |
| [第 4 课](04-http.md) | Streamable HTTP 与部署 | 无状态 HTTP 服务、健康检查、优雅退出 |
| [第 5 课](05-auth-audit.md) | 鉴权、身份与审计 | Bearer token 中间件、按调用者隔离数据、审计日志 |
| [第 6 课](06-writes.md) | 写操作要有人把关 | 草稿工具、申请工具、幂等键 |
| [第 7 课](07-security.md) | 安全专题 | 提示词注入的威胁模型和一组攻击用例 |
| [第 8 课](08-testing.md) | 测试 | 用内存传输做端到端测试 |
| [第 9 课](09-review.md) | 复盘与下一步 | 上线前检查清单 |

## 贯穿全课的例子

所有课程围绕同一个小项目：一个**笔记服务**的 MCP server。它有四个工具：

- `list_notes`、`get_note`：只读
- `create_note_draft`：写操作，但只创建草稿，由人在应用里发布
- `request_note_deletion`：高风险操作，AI 只能提交删除申请，不能真的删除

选笔记是因为业务足够简单，注意力可以放在 MCP 本身。把"笔记"换成你自己的业务对象，结构是一样的。

## 环境与版本

- Go 1.24 或更新
- 官方 Go SDK：`github.com/modelcontextprotocol/go-sdk`。课程里的代码在 **v1.8.0** 上编译并运行过
- Node.js（只用来跑调试工具 Inspector）
- 一个 MCP 客户端，课程用 Claude Code

SDK 和协议都在快速演进。遇到课程和实际行为不一致时，以 SDK 源码和 [pkg.go.dev 上的文档](https://pkg.go.dev/github.com/modelcontextprotocol/go-sdk/mcp)为准。

## 怎么学

1. **一次一课**，每课末尾有检查问题，答不上来就回头再看
2. **代码自己敲**：课程给出完整代码是为了让你能对照，不是让你复制
3. **每课都在客户端里实测**：MCP 的很多问题只有模型真的来调用时才会暴露
