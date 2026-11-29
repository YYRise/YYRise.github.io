# MPC 学习计划（8 周，每周约 6–8 小时）

> 配合 [01-knowledge.md](./01-knowledge.md) 使用。
> 原则：**先直觉、再动手、最后读论文**。每个阶段都有可以运行的练习和验收标准；验收没通过就先不进入下一阶段。
> 练习代码建议统一放在一个新目录，例如 `mpc-lab/`，用 Go 编写。

## 总览

| 周 | 主题 | 对应知识层 | 产出 |
|---|---|---|---|
| 1 | 密码学直觉：模运算、哈希、椭圆曲线 | L1–L2 | 一页自己的笔记 + 两个小程序 |
| 2 | 数字签名，以及 nonce 重用攻击 | L2 | 能复现"从两个签名还原私钥" |
| 3 | 秘密共享：加法共享、Shamir、Feldman VSS | L3 | 自己写的 Shamir + VSS 库 |
| 4 | DKG 与门限签名：跑通 tss-lib | L4、L6 | 自己写的最小 keygen + sign demo，并画出消息时序图 |
| 5 | 门限 ECDSA 深入：Paillier、MtA、零知识证明；EdDSA 对比 | L2、L5 | 一个 Paillier 加法同态 demo + 协议对比笔记 |
| 6 | Reshare、HD 派生、备份与恢复 | L4 | 跑通 reshare，并验证地址不变 |
| 7 | 安全：攻击案例与工程坑 | L7 | 一份针对 MPC 钱包的威胁模型与安全检查清单 |
| 8 | 综合项目：设计一个 MPC 钱包服务 | L6–L7 | 四类任务时序图 + 设计初稿 |

八周分成四个阶段，每个阶段验收通过才进入下一个，第 3 周的秘密共享是全程的核心。

```mermaid
flowchart LR
  A["第 1-2 周 打基础<br/>模运算 · 椭圆曲线<br/>签名 · nonce 攻击"] -->|验收通过| B["第 3-4 周 核心<br/>秘密共享（最重要）<br/>DKG · tss-lib"]
  B -->|验收通过| C["第 5-6 周 深入<br/>Paillier · MtA<br/>Reshare · HD · 恢复"]
  C -->|验收通过| D["第 7-8 周 落地<br/>威胁模型<br/>设计 MPC 钱包"]
```

---

## 第 1 周：密码学直觉

**目标**：不再被"模""曲线""点乘"这些词吓住。

**学习**
- 知识体系文档的第 1、2、3.1、3.2 节
- 《Real-World Cryptography》（David Wong）第 1–2 章（哈希）、第 5 章（密钥交换中的椭圆曲线部分）
- 可选：Coursera《Cryptography I》（Dan Boneh）第 1 周

**练习**
1. 用 Go 的 `math/big` 实现模逆元，验证"模 7 下 3 的逆元是 5"
2. 用 `github.com/btcsuite/btcd/btcec/v2` 生成私钥 x，算出公钥 P；再验证 `(a+b)·G == a·G + b·G`（用 `ScalarBaseMult` 和点加法）

**验收**
- 能用自己的话向别人解释"为什么从公钥推不出私钥"
- 能说出 secp256k1 和 ed25519 分别对应哪些链

---

## 第 2 周：数字签名与 nonce 重用攻击

**目标**：理解签名的结构，亲手体会"随机数 k 有多致命"。

**学习**
- 知识体系文档第 3.3 节
- 《Real-World Cryptography》第 7 章（签名）
- 搜索 "fail0verflow PS3 ECDSA"，了解 2010 年索尼 PS3 事件

**练习**
1. 手写一个**简化版 ECDSA**（只用 `btcec` 提供的点运算）：签名、验签
2. **攻击实验**：故意用同一个 k 签两条不同消息，根据公式还原私钥，并和原私钥比对
3. 用 `btcec/v2/ecdsa` 的标准实现签名，然后用你自己写的验签函数去验证，确认两者结果一致

**验收**
- 第 2 个练习能还原出私钥
- 能解释为什么 Schnorr 是"线性"的，而 ECDSA 不是

---

## 第 3 周：秘密共享

**目标**：真正掌握 MPC 的基础构件。**这一周最重要，建议多花时间。**

**学习**
- 知识体系文档第 3.4–3.6 节
- Shamir 1979 年的原论文 *How to Share a Secret*，只有两页，可以直接读

**练习**
1. 实现 `Split(secret, t, n) []Share` 和 `Combine(shares) secret`（参考知识体系文档 3.5 节的代码），在 secp256k1 的阶 N 下运算
2. 写测试：任意 t 份能还原；t-1 份还原出的值是错的
3. 实现 Feldman VSS：发牌时公开承诺，收到分片的一方验证；然后篡改某一份分片，确认验证失败
4. 实现一个"无发牌员"的 3 方加法共享 DKG：三方各自出一个随机数，只公开 `u_i·G`；用 `ScalarBaseMult` 验证加总后的公钥，确认它对应三个秘密之和

**验收**
- 所有测试通过
- 能用"两点确定一条直线"的比喻讲清楚 Shamir
- 能讲清楚："DKG 之后，私钥在哪里？" 答案：哪里都没有

---

## 第 4 周：跑通 tss-lib

**目标**：从"理解原理"进入"会用工业库"。

**学习**
- 知识体系文档第 3.7、3.8、3.12、3.15 节
- tss-lib 的 README，重点是 Keygen、Signing、Re-Sharing 三节，以及 "t+1 signers" 的说明
- 上游 `github.com/bnb-chain/tss-lib`（v2 或 v3）仓库里的 `ecdsa/keygen`、`ecdsa/signing` 测试文件，它们是最好的官方示例：用 channel 把各方连起来跑完整个协议

**练习**
1. 参照官方 README 和 `ecdsa/keygen`、`ecdsa/signing` 的测试，在 `mpc-lab/` 下自己写一个最小 demo：3 方在同一进程内跑 keygen，把每方的 `LocalPartySaveData` 存成文件，再读回来跑 sign。记录 `GeneratePreParams` 的耗时
2. **改参数实验**：分别用 `threshold = 1` 和 `threshold = 2` 运行，验证"t+1 方才能签名"；用不足的方数去签名，观察报错
3. **给消息打日志**：在你写的消息路由 channel 处打印每条消息的 `From`、`To`、是否广播、类型名。整理出 keygen（4 轮）和 sign（9 轮）的**消息时序图**
4. 查看你保存下来的 `LocalPartySaveData`，搞清楚里面哪些字段是秘密（`Xi`、Paillier 私钥等），哪些可以公开

**验收**
- 产出一张自己画的时序图（可以用 mermaid）
- 能说出"一个分片文件里，哪些字段一旦泄露就有风险"

---

## 第 5 周：门限 ECDSA 深入 + EdDSA 对比

**目标**：知道"为什么 ECDSA 难"，看懂论文的结构（不要求推导证明）。

**学习**
- 知识体系文档第 3.8、3.9、3.14 节
- **GG18** 论文：*Fast Multiparty Threshold ECDSA with Fast Trustless Setup*（Gennaro & Goldfeder，IACR ePrint 2019/114）。只读引言、协议概览和 MtA 那一节
- Trail of Bits 的 **ZKDocs**（zkdocs.com）：其中 Paillier 相关证明和 range proof 的条目
- **FROST** 论文：Komlo & Goldberg，IACR ePrint 2020/852。读引言和两轮签名的流程；另可浏览 RFC 9591
- 了解 **CGGMP21**：IACR ePrint 2021/060，只读摘要，知道它相对 GG18 改进了什么

**练习**
1. 实现一个最小的 **Paillier**：生成密钥、加密、解密；验证 `Dec(Enc(a) · Enc(b)) = a + b` 和 `Dec(Enc(a)^k) = k·a`
2. 用 Paillier 实现一个**不带零知识证明的玩具 MtA**：A 持有 a，B 持有 b，最终得到 `α + β = a·b mod N`。在代码注释里写明："缺少 ZK 证明时，恶意的 B 可以做什么？"
3. 对比 tss-lib 的 `ecdsa/signing` 和 `eddsa/signing` 目录：数一数各自有几轮，说出差别从哪里来

**验收**
- 能向别人解释"带手套孔的密封箱"比喻，以及 MtA 的作用
- 一张对比表：GG18、CGGMP21、FROST 各自的轮数、安全性、适用场景

---

## 第 6 周：Reshare、HD 派生、备份恢复

**目标**：掌握一个钱包"生命周期"内的所有操作。

**学习**
- 知识体系文档第 3.10、3.11 节
- tss-lib README 的 Re-Sharing 一节，以及 `ecdsa/resharing` 包
- BIP32 中关于非硬化派生（CKDpub）的部分
- tss-lib 中 `ecdsa/resharing` 的测试代码，以及 `crypto/ckd` 包里的派生函数

**练习**
1. **在 `mpc-lab/` 里写一个 reshare demo**（参照上游 README 和 `ecdsa/resharing` 的测试）：把 3 方 2-of-3 的分片 reshare 成新的 3 方，然后：
   - 验证公钥和地址**不变**
   - 用新分片能签名
   - 用"旧分片 + 新分片"混在一起签名会失败
2. 用 `crypto/ckd` 派生子公钥（例如路径 `m/0/1`），推出 EVM 地址；再用派生分片签名，确认签名能被子公钥验证
3. 设计一份**纸面方案**：用户手机丢了，怎么用备份分片恢复？恢复后需要立刻 reshare 吗？为什么？

**验收**
- reshare 之后地址不变，新分片能正常签名
- 能说出"为什么 MPC 里一般不用硬化派生"

---

## 第 7 周：安全

**目标**：建立"攻击者视角"，为将来的设计和审计打基础。

**学习**
- 知识体系文档第 3.13 节
- Fireblocks 关于 **BitForge** 的披露文章和技术报告（2023）
- Verichains 关于 **TSSHOCK** 的披露（2023，Black Hat USA）
- tss-lib 的 `SECURITY.md` 和 GitHub Security Advisories
- 如果你使用的是某个 fork 或第三方实现：对比它和上游的差异（`git log`、diff），看是否包含上述修复

**练习**
1. 写一份**威胁建模表**，针对一个典型的 MPC 钱包架构：手机 App、云端节点、消息协调服务、数据库、备份，分别回答"它被攻破后，攻击者能拿到什么、能做什么"
2. 根据上面的表整理一份**安全检查清单**（可以作为将来的审计输入），至少覆盖：分片存储、分片加密密钥的管理、传输加密、日志脱敏、reshare 后旧分片的删除、preParams 不复用、签名内容对用户可见（WYSIWYS）、所用实现是否包含已知漏洞的修复
3. 选一个你实际会用的 MPC 实现（例如某个版本的 tss-lib），回答：它是否包含 BitForge 的修复（例如对 Paillier 模数的零知识证明）？请在代码里给出证据

**验收**
- 威胁建模表 + 检查清单
- 对所选实现的安全状态有明确结论（"包含修复"或"不包含"，并附上证据）

---

## 第 8 周：综合项目——设计一个 MPC 钱包服务

**目标**：把前 7 周学到的东西串起来，产出一份 MPC 钱包服务的设计初稿。

**背景设定**：一个“手机 App + 云端 MPC 节点 + 协调服务”的多链钱包，门限由你来定，例如每个用户 3 份分片：1 份在手机，2 份在云端。

**练习**
1. 对四类任务（生成钱包 keygen、重分享 reshare、签名 sign、备份与恢复分片），分别画出 **App → 协调服务 → MPC 节点** 的完整时序图（可以用 mermaid），标出每一步传递的数据结构
2. 回答[知识体系文档](./01-knowledge.md)第 4 节列出的 5 个问题，答不出的列为待确认
3. 写**设计初稿**，内容包括：职责边界、App 与节点的通信方式、协调服务的接口、分片存储方案、超时与重试、可观测性、安全措施

**验收**
- 时序图 + 问题清单 + 设计初稿
- 能独立向别人讲清楚：一笔转账从用户点击到上链，MPC 部分经历了哪些步骤

---

## 资料清单

### 书籍与课程
- 《Real-World Cryptography》，David Wong：工程师视角，**首选**
- 《Serious Cryptography》第 2 版，Jean-Philippe Aumasson：补充
- Coursera《Cryptography I》，Dan Boneh：系统性的理论基础
- 《A Graduate Course in Applied Cryptography》，Boneh & Shoup：免费在线，当参考书查阅

### 论文（IACR ePrint 编号）
| 主题 | 论文 | 编号 |
|---|---|---|
| 秘密共享 | Shamir, *How to Share a Secret*（1979） | — |
| 2 方 ECDSA | Lindell, *Fast Secure Two-Party ECDSA Signing* | 2017/552 |
| GG18 | Gennaro & Goldfeder, *Fast Multiparty Threshold ECDSA with Fast Trustless Setup* | 2019/114 |
| GG20 | Gennaro & Goldfeder, *One Round Threshold ECDSA with Identifiable Abort* | 2020/540 |
| CGGMP21 | Canetti et al., *UC Non-Interactive, Proactive, Threshold ECDSA with Identifiable Aborts* | 2021/060 |
| FROST | Komlo & Goldberg, *FROST: Flexible Round-Optimized Schnorr Threshold Signatures* | 2020/852（另见 RFC 9591） |

### 代码与工具
- `github.com/bnb-chain/tss-lib`：本计划使用的 Go 实现（v2 或 v3），README 和测试是最好的示例
- ZKDocs（Trail of Bits）：TSS 中用到的零知识证明，配有实现注意事项

### 安全事件
- BitForge（Fireblocks，2023）
- TSSHOCK（Verichains，2023）
- PS3 ECDSA nonce 重用（fail0verflow，2010）

---

## 学习方法建议

1. **每周写一页自己的话**：如果不能不看资料讲清楚，就是还没懂
2. **代码优先于公式**：每个概念都用几十行 Go 实现一个玩具版本；玩具实现**只用于学习，永远不要用在生产环境**
3. **卡住时换个角度**：针对某个概念，换一个比喻、自己出几道题，或者找人帮你检查练习代码
4. **第 4 周之后，每周花 1 小时读开源实现的代码**，把学到的概念和代码里的实现对上号
