# 学习笔记

从零开始的学习材料，面向熟悉后端开发（主要是 Go）的工程师。

<div class="cards">
<a class="card" href="mcp/index.html">
<strong>MCP 入门课程</strong>
<span>Model Context Protocol：让 AI 应用调用你的服务。9 课，从 hello 工具到带鉴权、审计和测试的远程服务，示例基于官方 Go SDK。</span>
</a>
<a class="card" href="mpc/index.html">
<strong>MPC 学习资料</strong>
<span>Multi-Party Computation：私钥从不完整存在的钱包。一份概念讲解，加一份 8 周的动手学习计划。</span>
</a>
<a class="card" href="crypto/index.html">
<strong>密码学笔记</strong>
<span>工作中遇到的密码学概念，一个概念一篇。第一篇：HKDF，从一把主密钥派生出很多把密钥。</span>
</a>
</div>

MCP 和 MPC 这两个缩写只差一个字母顺序，但完全是两回事：

| | MCP | MPC |
|---|---|---|
| 全称 | Model Context Protocol | Secure Multi-Party Computation |
| 属于 | AI 应用的集成协议 | 密码学 |
| 解决的问题 | AI 模型怎样以统一的方式调用外部工具、读取外部数据 | 多方怎样在不暴露各自秘密的前提下共同完成计算（例如签名） |
| 你会写的代码 | 一个提供工具的 server | 密钥生成、门限签名的协议节点 |
