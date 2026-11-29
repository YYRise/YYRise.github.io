# 学习笔记

个人学习站（MCP 入门课程、MPC 学习资料），用 Go 把 Markdown 渲染成静态 HTML，通过 GitHub Pages 发布。

## 构建

```sh
cd src && GOWORK=off go run ./build
```

源文件在 `src/content/`，输出到仓库根目录。重新生成代码高亮样式：`cd src && GOWORK=off go run ./build -css`。

## 本地预览

```sh
python3 -m http.server -d . 8000
```

然后访问 http://localhost:8000。
