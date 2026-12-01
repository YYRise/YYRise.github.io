# HKDF：从一把主密钥派生出很多把密钥

> 目标读者：熟悉后端开发，但没有密码学背景。
> 读完能回答：HKDF 内部做了什么；salt 和 info 各起什么作用；什么时候该用 HKDF，什么时候不该用；怎样用 Go 标准库实现"每条记录一把密钥"的加密存储。

---

## 1. 先搞清楚：它解决什么问题

### 1.1 一个常见场景

服务端要把一些敏感数据加密后存进数据库，比如用户的 TOTP 密钥（手机验证器里那串种子）。手里有一把配置好的**主密钥**，问题是：

- 所有用户都直接用这把主密钥加密，行不行？
- 加密 TOTP 和加密 API 私钥，能用同一把密钥吗？
- 主密钥是一串 50 个字符的字符串，而 AES-256 要的是**恰好 32 字节、而且均匀随机**的密钥，怎么转换？

**KDF**（Key Derivation Function，密钥派生函数）就是用来回答这些问题的：输入一份"原始密钥材料"，输出一把或多把可以直接使用的密钥。

> **比喻**：主密钥是总钥匙，KDF 是配钥匙机。总钥匙锁在保险柜里不直接用，每扇门用配钥匙机配一把专用钥匙。一把专用钥匙丢了，只影响那一扇门。

### 1.2 KDF 分两大类，用错了代价很大

| | 密码类 KDF | 高熵类 KDF |
|---|---|---|
| 代表 | Argon2、scrypt、bcrypt、PBKDF2 | **HKDF** |
| 输入 | 人设置的密码，比如 `123456`、`Summer2026!` | 本身已经足够随机的密钥，比如 32 字节随机数、ECDH 协商出的共享秘密 |
| 设计目标 | **故意变慢、故意吃内存**，让暴力猜密码变贵 | **快**，把已有的随机性整理成需要的格式和长度 |
| 一次耗时 | 几十到几百毫秒，可能占用上百 MiB 内存 | 微秒级，几乎不占内存 |
| 能不能互相替代 | 用在高熵输入上：白白浪费资源 | 用在人设的密码上：**不安全**，攻击者猜密码很便宜 |

**判断标准只有一个：输入的熵够不够高。**

- 人想出来的密码熵很低，攻击者可以一个个猜，必须用慢的 KDF 拖住他。
- 已经是长随机数，猜不过来，用慢的 KDF 只是浪费 CPU 和内存。

<details class="note"><summary>真实教训：在高熵输入上用 Argon2 会怎样？</summary>

假设一个服务用 Argon2id（每次 100 MiB 内存）从"服务端 50 位随机密钥 + 用户标识"派生加密密钥，而且每次校验验证码都要解密一次。结果是：

- 每个请求固定占用 100 MiB 内存，几个请求同时到达，单个 pod 的内存就冲到几百 MiB，触发自动扩容；
- Go 运行时空闲时要几分钟才把这些内存还给操作系统，接连几次请求还会叠加；
- 安全上没有得到任何好处，因为输入里那 50 位随机密钥本来就猜不出来。

换成 HKDF 之后，同样的派生只需要几微秒。

</details>

### 1.3 熵和"高熵"

前面反复说"高熵输入用 HKDF，低熵输入用 Argon2"。这一节把"熵"讲清楚，因为整篇文章的判断都建立在它上面。

#### 熵衡量的是"有多难猜"

熵（entropy）衡量一个值的不确定性，单位是位（bit）。最简单的情况：

> 如果一个值是从 **N 个等可能的取值**里随机选出来的，它的熵就是 **log₂N 位**。

- 抛一次硬币：2 种可能，1 位熵；
- 6 位数字验证码：10⁶ 种可能，log₂10⁶ ≈ 20 位熵；
- 32 字节随机数：2²⁵⁶ 种可能，256 位熵。

n 位熵意味着攻击者最多要猜 2ⁿ 次，平均猜一半，也就是 2ⁿ⁻¹ 次。每多 1 位，要猜的次数就翻一倍。

#### 随机字符串的熵怎么算

字符串里每个字符都从同一个字符集里**独立、均匀**地随机选取时：

```
熵 = 长度 × log₂(字符集大小)
```

| 输入 | 计算 | 大约的熵 |
|---|---|---|
| 6 位数字验证码 | 6 × log₂10 | 20 位 |
| 12 位随机字母和数字 | 12 × log₂62 | 71 位 |
| 50 位随机字母和数字 | 50 × log₂62 | 297 位 |
| 50 位随机字母、数字加 14 个符号 | 50 × log₂76 | 312 位 |
| 26 位 base32（Go 的 `rand.Text()`） | 26 × log₂32 | 130 位 |
| 32 字节随机数 | 32 × 8 | 256 位 |
| 人设的"强密码" | 没法这么算，见下文 | 现实中常常只有 30–50 位，甚至更低 |

#### 关键：熵取决于"怎么生成"，不取决于"看起来怎样"

上面的公式有个前提：**每个字符都是真随机选出来的**。只要不满足这个前提，字符串看起来再复杂也没用。

| 例子 | 看起来 | 实际的熵 | 原因 |
|---|---|---|---|
| `P@ssw0rd2026!` | 13 位，大小写、数字、符号都有 | 很低 | 人选的密码有规律，攻击者的字典里早就有这种"单词 + 替换 + 年份 + 感叹号"的组合 |
| 用 `math/rand`、以当前时间为种子生成的 50 位字符串 | 和真随机的一模一样 | 约等于种子的熵 | 种子只是一个时间戳，攻击者把附近时间的种子挨个试一遍，就能重现整串字符 |
| `sha256(用户邮箱)` | 64 位十六进制，像随机数 | 约等于邮箱本身的熵 | **哈希不增加熵**：攻击者把可能的邮箱挨个哈希一遍，就能对上 |
| 时间戳、自增 ID、手机号 | 一串数字 | 很低 | 范围可以预测 |
| UUID v4 | 32 位十六进制 | 122 位 | 128 位里有 6 位是固定的版本号和变体标记 |
| UUID v7 | 32 位十六进制 | 74 位随机，其余是时间戳 | 前 48 位是毫秒时间戳，可以预测 |

所以判断一个值是不是高熵，要问的是：**它是怎么来的？攻击者要猜多少次才能猜中？**

#### 为什么 128 位就算"高熵"

2¹²⁸ ≈ 3.4 × 10³⁸。假设攻击者每秒能猜 1 万亿（10¹²）次，猜完要大约 10¹⁹ 年，是宇宙年龄（约 1.4 × 10¹⁰ 年）的 7 亿倍。所以业界一般把 **128 位**当作"猜不动"的门槛：

- 对称密钥最少 128 位，常用 256 位；
- API token、会话 ID 至少 128 位随机；
- 量子计算会把对称密钥的强度大约减半，所以长期要保密的数据用 256 位。

低于这个门槛的输入，攻击者就有可能挨个猜，这时才需要 Argon2 这类慢函数去拖住他。

#### 慢 KDF 能救低熵输入，但只能"拖慢"

以一个 40 位熵的人设密码为例，总共约 1.1 × 10¹² 种可能：

| 用什么派生密钥 | 每猜一次的成本 | 单核猜完要多久 |
|---|---|---|
| SHA-256 / HKDF | 约 1 纳秒 | 约 1 秒（按每秒 10¹² 次的算力） |
| Argon2id（每次 0.1 秒、100 MiB） | 0.1 秒加 100 MiB 内存 | 约 3500 年 |

慢 KDF 让每次猜测都变贵，但没有增加熵：攻击者加机器、加显卡，时间还会成比例地缩短。所以：

- **低熵输入**（人设的密码）：必须用慢 KDF，同时还要提高密码本身的熵，比如限制最短长度、加限流；
- **高熵输入**（随机密钥）：本来就猜不动，慢 KDF 只是白白浪费资源，用 HKDF 即可。

#### 在 Go 里生成高熵值

```go
package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
)

func main() {
	// 32 random bytes: 256 bits of entropy. Use this for keys.
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		panic(err)
	}
	fmt.Println(hex.EncodeToString(key))

	// Go 1.24+: 26 base32 characters, at least 128 bits of entropy.
	// Handy for tokens that must be typed or put in URLs.
	fmt.Println(rand.Text())
}
```

要点：

- 一定要用 **`crypto/rand`**，它从操作系统的安全随机源取数据；
- **不要用 `math/rand`** 生成任何密钥、token 或验证码，它是给模拟和测试用的，输出可以预测；
- 需要人能读的字符串，用 `rand.Text()`，或者先生成随机字节再做 base32、base64 编码。不要自己写"从字符表里挑字符"的循环，容易因为取模不均匀而损失熵。

> **一句话记住**：熵看的是"攻击者要猜多少次"，不是"字符串有多长、多复杂"。只有用安全随机源生成、并且至少有 128 位的值，才算高熵。

---|---|
| 6 位数字密码 | 20 位，一台电脑瞬间猜完 |
| 人设的"强密码" | 30–50 位，现实中往往更低 |
| 50 个随机字母和数字 | 约 297 位（每个字符 log₂62 ≈ 5.95 位） |
| 32 字节随机数 | 256 位 |

一般认为 128 位以上就猜不动了，这就是"高熵"。

---

## 2. 前置知识：哈希和 HMAC

HKDF 完全是用 HMAC 搭起来的，先花两分钟弄清楚 HMAC。

### 2.1 哈希

哈希函数（如 SHA-256）把任意长度的输入变成固定长度的输出：

- 同样的输入，输出永远相同；
- 输入改一个比特，输出面目全非；
- 从输出反推输入不可行。

SHA-256 输出 32 字节，SHA-512 输出 64 字节。

### 2.2 HMAC：带密钥的哈希

HMAC（Hash-based Message Authentication Code）在哈希上加了一把密钥：

```
HMAC(key, message) = 一个看起来完全随机的输出，长度和底层哈希一样
```

关键性质：**不知道 key，就算不出、也预测不了 HMAC 的输出**。所以 HMAC 常用来做两件事：

1. 验证消息没被篡改，比如 API 签名、Webhook 签名；
2. 当作"伪随机函数"：用一把密钥，把任意输入映射成一串随机字节。HKDF 用的就是这个性质。

<details class="note"><summary>HMAC 内部是怎么算的？</summary>

```
HMAC(K, m) = H( (K ⊕ opad) ‖ H( (K ⊕ ipad) ‖ m ) )
```

- `H` 是底层哈希，比如 SHA-256；
- `ipad`、`opad` 是两个固定的常量（0x36 和 0x5c 重复填满一个块）；
- `‖` 表示拼接，`⊕` 表示异或。

简单说就是用密钥的两种变形，套两层哈希。为什么不直接 `H(K ‖ m)`？因为 SHA-256 这类哈希有"长度扩展攻击"：知道 `H(K ‖ m)`，不需要 K 也能算出 `H(K ‖ m ‖ 追加内容)`。套两层就堵住了这个问题。

**长度扩展攻击的例子**

假设某个服务用 `sig = SHA256(secret ‖ 请求参数)` 给请求签名。攻击者截获了一条合法请求：

```
请求参数: user=alice&amount=100
签名:     958cd0ee...5fa646b5
```

攻击者不知道 secret，但能伪造一条 `amount=1000000` 的请求，签名照样验证通过。原因在于 SHA-256 的算法本身：

1. 它把输入切成 64 字节一块，从固定的初始状态出发，每吃进一块就更新一次内部状态（8 个 32 位整数）；
2. 最后一块后面要补"填充"：一个 `0x80`、若干 `0x00`，再加 8 字节的输入总长度；
3. **输出就是最后的内部状态**，原样吐出来。

所以拿到 `sig`，就等于拿到了"吃完 `secret ‖ 请求参数 ‖ 填充` 之后"的内部状态。把它当作起点，接着往里喂新内容，算出来的结果和服务端从头计算 `secret ‖ 请求参数 ‖ 填充 ‖ 新内容` 完全一样。攻击者唯一要知道的是 secret 的**长度**（用来算填充），不知道也可以从 1 开始一个个试。

伪造的请求长这样（中间那串就是填充）：

```
user=alice&amount=100\x80\x00\x00...\x00\x01(&amount=1000000
```

很多 Web 框架遇到重复参数时取最后一个值，服务端就会读到 `amount=1000000`。

可以跑一下这段 Go 代码亲眼看看。它借用了标准库 `sha256` 的状态序列化格式，把签名"塞回"哈希里接着算：

```go
package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding"
	"encoding/binary"
	"fmt"
	"hash"
)

// 服务端的密钥，攻击者不知道内容，只知道（或猜出）长度是 16
var secret = []byte("s3cr3t-key-16byt")

// 错误的签名方式：sig = SHA256(secret ‖ msg)
func naiveSign(msg []byte) []byte {
	h := sha256.Sum256(append(append([]byte{}, secret...), msg...))
	return h[:]
}

// sha256Padding 返回 SHA-256 给 n 字节输入补的填充：0x80、若干 0x00、8 字节的比特长度
func sha256Padding(n int) []byte {
	pad := []byte{0x80}
	for (n+len(pad))%64 != 56 {
		pad = append(pad, 0)
	}
	return binary.BigEndian.AppendUint64(pad, uint64(n)*8)
}

// resume 把一个 SHA-256 输出还原成哈希的内部状态，好"接着算"。
// 借用标准库的状态序列化格式："sha\x03" | 32 字节状态 | 64 字节缓冲 | 8 字节已处理长度
func resume(sum []byte, processed int) hash.Hash {
	state := append([]byte("sha\x03"), sum...)
	state = append(state, make([]byte, 64)...)
	state = binary.BigEndian.AppendUint64(state, uint64(processed))
	h := sha256.New()
	if err := h.(encoding.BinaryUnmarshaler).UnmarshalBinary(state); err != nil {
		panic(err)
	}
	return h
}

func main() {
	// 1. 攻击者截获一条合法请求和它的签名
	msg := []byte("user=alice&amount=100")
	sig := naiveSign(msg)

	// 2. 攻击者构造新消息：原消息 ‖ 填充 ‖ 追加内容
	const keyLen = 16
	pad := sha256Padding(keyLen + len(msg))
	extra := []byte("&amount=1000000")
	forged := append(append(append([]byte{}, msg...), pad...), extra...)

	// 3. 从旧签名接着算，全程没用到 secret
	h := resume(sig, keyLen+len(msg)+len(pad))
	h.Write(extra)
	forgedSig := h.Sum(nil)

	fmt.Printf("伪造消息: %q\n", forged)
	fmt.Println("H(K‖m) 验证通过:", hmac.Equal(naiveSign(forged), forgedSig))

	// 4. 同样的手法对 HMAC 无效
	mac := hmac.New(sha256.New, secret)
	mac.Write(msg)
	h2 := resume(mac.Sum(nil), keyLen+len(msg)+len(pad))
	h2.Write(extra)
	mac.Reset()
	mac.Write(forged)
	fmt.Println("HMAC 验证通过:", hmac.Equal(mac.Sum(nil), h2.Sum(nil)))
}
```

输出：

```
伪造消息: "user=alice&amount=100\x80\x00...\x00\x01(&amount=1000000"
H(K‖m) 验证通过: true
HMAC 验证通过: false
```

HMAC 为什么不怕？HMAC 对外输出的是**外层**哈希 `H((K ⊕ opad) ‖ 内层结果)` 的状态。攻击者能接着外层往下算，但得到的是"内层结果后面多了一段"的哈希，而服务端验证伪造消息时，会先用 K 重算整个内层，再套外层，两者对不上。想让它们对上，就得知道内层的值，而内层算的时候用了 K。

另外几点：

- SHA-512、SHA-256 都有这个问题；SHA-3、BLAKE2/3 的设计天然不受影响，截断输出的 SHA-512/256 也不受影响；
- 结论不变：**要用密钥做签名，就用 HMAC**，不要自己拼 `H(key ‖ msg)`。

用 Go 时不用自己实现，标准库 `crypto/hmac` 就有。

</details>

---

## 3. HKDF 的两步：Extract 和 Expand

HKDF 由 RFC 5869 定义，名字就是 **H**MAC-based **K**ey **D**erivation **F**unction。它分两步：

```mermaid
flowchart LR
  IKM["IKM<br/>原始密钥材料<br/>（主密钥）"] --> E
  S["salt<br/>盐（可选）"] --> E
  E["① Extract<br/>PRK = HMAC(salt, IKM)"] --> PRK["PRK<br/>伪随机密钥<br/>长度 = 哈希输出长度"]
  PRK --> X
  I["info<br/>用途/上下文"] --> X
  L["L<br/>要多少字节"] --> X
  X["② Expand<br/>按 info 拉伸出 L 字节"] --> OKM["OKM<br/>输出的密钥"]
```

| 名称 | 全称 | 是什么 |
|---|---|---|
| IKM | Input Keying Material | 输入的原始密钥材料，比如主密钥 |
| salt | — | 盐，一串随机数或固定值，可以省略 |
| PRK | Pseudo-Random Key | Extract 的输出，一把"整理好的"中间密钥 |
| info | — | 上下文信息，说明这把密钥的用途和归属 |
| L | Length | 想要的输出长度，单位是字节 |
| OKM | Output Keying Material | 最终输出的密钥 |

### 3.1 第一步 Extract：把随机性"浓缩"成标准格式

```
PRK = HMAC-Hash(salt, IKM)
```

注意 salt 在这里是 HMAC 的**密钥**，IKM 是**消息**。没有 salt 时，用全零字节代替（长度等于哈希输出长度）。

为什么需要这一步？因为 IKM 可能"随机但不均匀"。比如：

- 一个 50 字符的字母数字字符串，每个字节只用了 256 种取值里的 62 种；
- 椭圆曲线 ECDH 协商出的共享秘密，有数学结构，不是均匀随机的字节。

Extract 把这些熵"搅匀"，输出一把长度固定、每一位都均匀随机的 PRK。

> **比喻**：IKM 像一堆成色不一的金矿石，Extract 把它熔炼成标准规格的金锭。

### 3.2 第二步 Expand：按用途拉伸出需要的密钥

```
T(0) = 空
T(1) = HMAC-Hash(PRK, T(0) ‖ info ‖ 0x01)
T(2) = HMAC-Hash(PRK, T(1) ‖ info ‖ 0x02)
T(3) = HMAC-Hash(PRK, T(2) ‖ info ‖ 0x03)
...
OKM  = T(1) ‖ T(2) ‖ T(3) ‖ ... 的前 L 字节
```

- 用 PRK 当密钥，把 info 和一个计数器喂给 HMAC；
- 一轮 HMAC 不够长，就把上一轮的结果接进去再算一轮，直到凑够 L 字节；
- 最多能输出 255 × 哈希长度，SHA-256 是 8160 字节，SHA-512 是 16320 字节。

我们最常见的需求是 32 字节的 AES-256 密钥。SHA-256 刚好一轮（32 字节），SHA-512 一轮输出 64 字节，取前 32 字节。**所以 Expand 通常只跑一次 HMAC。**

> **比喻**：Expand 是用金锭打首饰。info 是订单上写的"给谁、做什么"，订单不同，打出来的首饰就完全不同，但用的都是同一块金锭。

### 3.3 整体只有两三次 HMAC

把两步加起来，派生一把 32 字节密钥只需要 2 次 HMAC，也就是 4 次哈希运算，耗时在微秒级。这也是 HKDF 能放在请求热路径上的原因。

---

## 4. 四个输入怎么选

### 4.1 IKM：必须本身就是高熵的

这是 HKDF 唯一的硬性前提。HKDF **不会增加熵**，只会整理熵：

- IKM 是 32 字节随机数 → 输出就有 256 位强度；
- IKM 是 `123456` → 输出看起来很随机，但攻击者只要把 100 万个 6 位数都跑一遍 HKDF 就能对上，非常快。

### 4.2 info：区分"给谁、做什么用"

info 是 HKDF 最有用的参数。同一个 IKM，info 不同，输出的密钥就互不相关，知道其中一把也推不出另一把。

常见写法是把这几样拼进去：

```
info = "应用名" + ":" + "用途" + ":" + "版本" + ":" + "归属者ID"
例如   "myapp:user.totp:v2:7f3c...e1"
```

| 成分 | 作用 |
|---|---|
| 应用名 | 同一把主密钥万一被多个系统使用，也不会撞车 |
| 用途 | 加密 TOTP 的密钥和加密 API 私钥的密钥自动分开，叫做"密钥分离" |
| 版本 | 以后改格式时，新旧密钥天然不同 |
| 归属者 ID | 每个用户一把密钥。把 A 的密文复制到 B 那一行，用 B 的 ID 派生出来的密钥解不开 |

归属者 ID 要选**永远不会变**的字段，比如 user_id，不要用 email。用 email 的话，用户改邮箱后，旧数据就解不开了。

### 4.3 salt：可选，但加上更好

RFC 5869 的建议：有条件就加随机 salt，没有也不会不安全。

| 做法 | 效果 |
|---|---|
| 不加 salt | 同一个用户、同一个用途，每次派生出同一把密钥 |
| 每次加密时生成 16 字节随机 salt，和密文存在一起 | 同一个用户每次重新加密，用的密钥都不同，可以进一步降低 nonce 重复的风险（见 6.3） |

salt 不需要保密，和密文一起存就行。

### 4.4 L：要多少给多少

AES-256 要 32 字节，HMAC-SHA256 的签名密钥一般也给 32 字节。需要几把密钥，可以分别用不同 info 各派生一次，也可以一次派生更长的输出再切开，前一种更清晰。

---

## 5. 用哪种哈希：SHA-256 还是 SHA-512

HKDF 不绑定具体哈希，HMAC 能用的哈希都可以。Go 标准库里直接可用的：

| 哈希 | Go 包 | 一轮输出 | 说明 |
|---|---|---|---|
| SHA-256 | `crypto/sha256` | 32 字节 | 最常用，TLS 1.3、Signal 等默认都用它 |
| SHA-384 / SHA-512 | `crypto/sha512` | 48 / 64 字节 | 安全余量更大。在没有 SHA 硬件指令的 64 位 CPU 上，SHA-512 反而比 SHA-256 快 |
| SHA3-256 / SHA3-512 | `crypto/sha3`（Go 1.24 起） | 32 / 64 字节 | 和 SHA-2 设计完全不同，可以作为"万一 SHA-2 出问题"的备选 |

怎么选：

- **强度上两者都够。** HKDF 依赖的是 HMAC "输出不可预测"这一性质，HMAC-SHA256 有 256 位强度，SHA-256 抗碰撞只有 128 位这一点和 HKDF 无关。考虑量子计算，对称算法强度大约减半，HMAC-SHA256 和 AES-256 都还剩 128 位，仍然被认为是安全的。
- **整条链路的上限卡在别处。** 最终输出的是 32 字节的 AES-256 密钥，强度上限就是 256 位；更现实的风险是主密钥本身被泄露。
- **性能差别可以忽略。** 一次派生只有两三次 HMAC。
- 想要更大的安全余量，选 SHA-512 也完全没有问题，代码只改一个参数。

无论选哪个，**一旦选定，它就是数据格式的一部分**：用 SHA-512 派生的密钥，换成 SHA-256 就解不开了。要换，就升一个格式版本号（见 6.4）。

---

## 6. 用 Go 实现

Go 1.24 起，HKDF 进了标准库 `crypto/hkdf`，不再需要 `golang.org/x/crypto/hkdf`。

```go
// One call does Extract + Expand.
key, err := hkdf.Key(sha512.New, ikm, salt, info, 32)

// Or the two steps separately.
prk, err := hkdf.Extract(sha512.New, ikm, salt)
okm, err := hkdf.Expand(sha512.New, prk, info, 32)
```

### 6.1 手写一遍，和标准库对答案

下面这段代码按第 3 节的公式手写 HKDF-SHA256，再和标准库的结果比对。输入用的是 RFC 5869 附录 A 的 Test Case 1。

```go
package main

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

func mustHex(s string) []byte { b, _ := hex.DecodeString(s); return b }

// manualHKDF follows RFC 5869 step by step.
func manualHKDF(ikm, salt []byte, info string, l int) []byte {
	// Extract: salt is the HMAC key, IKM is the message.
	m := hmac.New(sha256.New, salt)
	m.Write(ikm)
	prk := m.Sum(nil)

	// Expand: T(i) = HMAC(PRK, T(i-1) || info || i)
	var okm, t []byte
	for i := byte(1); len(okm) < l; i++ {
		m := hmac.New(sha256.New, prk)
		m.Write(t)
		m.Write([]byte(info))
		m.Write([]byte{i})
		t = m.Sum(nil)
		okm = append(okm, t...)
	}
	return okm[:l]
}

func main() {
	ikm := mustHex("0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b")
	salt := mustHex("000102030405060708090a0b0c")
	info := string(mustHex("f0f1f2f3f4f5f6f7f8f9"))

	std, _ := hkdf.Key(sha256.New, ikm, salt, info, 42)
	fmt.Println("std   ", hex.EncodeToString(std))
	fmt.Println("manual", hex.EncodeToString(manualHKDF(ikm, salt, info, 42)))
}
```

输出（两行一致，并且和 RFC 给出的期望值相同）：

```
std    3cb25f25faacd57a90434f64d0362f2a2d2d0a90cf1a5a4c5db02d56ecc4c5bf34007208d5b887185865
manual 3cb25f25faacd57a90434f64d0362f2a2d2d0a90cf1a5a4c5db02d56ecc4c5bf34007208d5b887185865
```

这里要 42 字节，SHA-256 一轮只出 32 字节，所以 Expand 跑了两轮，取 T(1) 全部加 T(2) 的前 10 字节。

### 6.2 实战：每条记录一把密钥的加密存储

把 HKDF 和 AES-256-GCM 组合起来，就是一个完整的"加密后存数据库"方案：

```mermaid
flowchart TB
  M["主密钥（配置里，高熵）"] --> H
  S["salt：每次随机 16 字节"] --> H
  I["info：应用:用途:版本:user_id"] --> H
  H["HKDF-SHA512"] --> K["这条记录专用的 32 字节密钥"]
  K --> G
  N["nonce：每次随机 12 字节"] --> G
  P["明文"] --> G
  G["AES-256-GCM"] --> C["密文 + 16 字节认证标签"]
  C --> OUT["存库：v2: + base64(salt ‖ nonce ‖ 密文)"]
  S --> OUT
  N --> OUT
```

```go
package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

const prefix = "v2:"

// deriveKey turns the master key into a per-record AES-256 key.
func deriveKey(master, salt []byte, purpose, owner string) ([]byte, error) {
	info := "app:" + purpose + ":v2:" + owner
	return hkdf.Key(sha512.New, master, salt, info, 32)
}

func Seal(master []byte, purpose, owner string, plaintext []byte) (string, error) {
	salt := make([]byte, 16)
	nonce := make([]byte, 12)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	key, err := deriveKey(master, salt, purpose, owner)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	out := append(append(salt, nonce...), gcm.Seal(nil, nonce, plaintext, nil)...)
	return prefix + base64.StdEncoding.EncodeToString(out), nil
}

func Open(master []byte, purpose, owner, s string) ([]byte, error) {
	if !strings.HasPrefix(s, prefix) {
		return nil, errors.New("unknown format")
	}
	raw, err := base64.StdEncoding.DecodeString(s[len(prefix):])
	if err != nil {
		return nil, err
	}
	if len(raw) < 16+12+16 {
		return nil, errors.New("too short")
	}
	salt, nonce, ct := raw[:16], raw[16:28], raw[28:]
	key, err := deriveKey(master, salt, purpose, owner)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, nonce, ct, nil)
}

func main() {
	// Demo only. A real master key comes from a secret store, never from source code.
	master := []byte("example-master-key-do-not-use-in-production-000000")

	s, _ := Seal(master, "user.totp", "user-A", []byte("JBSWY3DPEHPK3PXP"))
	fmt.Println(s)

	p, err := Open(master, "user.totp", "user-A", s)
	fmt.Printf("A 解密: %s %v\n", p, err)

	_, err = Open(master, "user.totp", "user-B", s)
	fmt.Println("换成 B:", err)
}
```

输出（第一行每次运行都不同，因为 salt 和 nonce 是随机的）：

```
v2:H1oKpRZUDg6wObR+RfJrbhhezo2v0tre/mwhWJFlEjuXm9/LnUeOghuT/NnnnqHY50a7kqHPbeee9xOy
A 解密: JBSWY3DPEHPK3PXP <nil>
换成 B: cipher: message authentication failed
```

最后一行就是 info 里放 user_id 的效果：密文被搬到别人名下，派生出的密钥不对，GCM 的认证标签校验失败，直接报错。

### 6.3 每个随机数各管什么

| 随机数 | 长度 | 管什么 | 不随机会怎样 |
|---|---|---|---|
| salt | 16 字节 | 让同一个用户每次加密都派生出不同的密钥 | 不算漏洞，只是少一层保护 |
| nonce | 12 字节 | 让同一把密钥的每次加密都不同 | **严重**：同一把密钥下 nonce 重复，GCM 会泄露两段明文的异或值，还可能让攻击者伪造密文 |

本方案里 salt 每次都随机，所以每次加密的密钥本来就不同。就算 nonce 生成写错了（比如永远是全零），影响也只限于单条记录。这就是"每条记录派生一把密钥"比"所有记录共用主密钥"多出的那一层保险。

<details class="note"><summary>一个真实的 nonce bug</summary>

```go
nonce := make([]byte, nonceSize)
if _, err := rand.Read(salt); err != nil { // should be rand.Read(nonce)
	return "", err
}
```

复制粘贴时少改了一个变量名，nonce 永远是全零，测试也全部能通过，因为加密和解密用的是同一个全零 nonce。幸好那段代码每次都用随机 salt 派生新密钥，才没有变成真正的漏洞。

教训：写加密代码要有测试专门检查"同一明文加密两次，密文必须不同"。

</details>

### 6.4 格式里一定要带版本号

`v2:` 这个前缀看起来不起眼，却决定了以后能不能改：

- 它约定了这一版用的哈希（SHA-512）、info 格式、加密算法和字段顺序；
- 读数据时先看前缀，就知道该用哪套逻辑解密；
- 以后要换算法或轮换主密钥，就定一个 `v3:`。新旧数据可以同时存在，逐步迁移。

前缀选 `v2:` 这种带冒号的形式，是因为标准 base64 的字符表里没有冒号，不会和不带前缀的旧数据混淆。反过来，如果把版本号做成二进制里的第一个字节，旧数据第一个字节是随机 salt，可能恰好等于版本号，就会误判。

---

## 7. 常见误区

| 误区 | 正确做法 |
|---|---|
| 用 HKDF 处理用户密码 | 用户密码用 Argon2id 或 bcrypt。HKDF 只用于高熵输入 |
| 用 Argon2 处理高熵密钥 | 浪费 CPU 和内存，安全上没有收益，用 HKDF |
| 所有用途共用一把密钥 | 用不同的 info 为每种用途派生独立的密钥 |
| info 里放会变的字段，比如 email | 放永远不变的 ID |
| 把 HKDF 当成加密 | HKDF 只生成密钥，加密还要靠 AES-GCM 这类算法 |
| 以为 HKDF 能"增强"弱密钥 | HKDF 不增加熵，输入多弱，输出就多弱 |
| 换了哈希或 info 格式，但不改版本号 | 已有数据会全部解不开。任何一项变化都要升版本号 |
| 在源码里写死主密钥 | 主密钥放进密钥管理服务或保密配置，代码里只读取 |

---

## 8. 小结

- **HKDF = Extract + Expand**，两步都是 HMAC：Extract 把原始密钥材料整理成均匀的 PRK，Expand 按 info 拉伸出所需长度的密钥。
- **前提是输入本身高熵。** 人设的密码用 Argon2，随机密钥用 HKDF，两者不能互换。
- **info 是灵魂**：放进用途和归属者 ID，实现密钥分离，防止密文被挪用。
- **salt 可选但推荐**：每次随机生成，和密文存在一起。
- **SHA-256 和 SHA-512 都够用**，选定后就成了数据格式的一部分。
- **加密格式要带版本号**，否则以后什么都不敢改。

## 9. 练习

1. 运行 6.1 的代码，把 L 改成 32、64、100，观察 Expand 跑了几轮，输出前 32 字节是否保持不变。
2. 把 6.1 的 `sha256.New` 换成 `sha512.New`，同样的输入要 42 字节，Expand 要跑几轮？
3. 在 6.2 的基础上，用 `"user.totp"` 加密，再用 `"teamapi.sk"` 作为用途解密，观察结果。
4. 写一个测试：同一个明文加密 1000 次，检查密文两两不同。再故意把 `rand.Read(nonce)` 改成 `rand.Read(salt)`，看测试能不能抓住这个 bug。（提示：在本方案里抓不住，因为 salt 也在变。想一想，要怎么写测试才能直接检查 nonce？）
5. 设计 `v3`：要支持主密钥轮换，格式里需要多存什么？解密时怎么找到对应的主密钥？

## 参考

- [RFC 5869: HMAC-based Extract-and-Expand Key Derivation Function (HKDF)](https://www.rfc-editor.org/rfc/rfc5869)
- [Go 标准库 crypto/hkdf](https://pkg.go.dev/crypto/hkdf)
- [RFC 2104: HMAC](https://www.rfc-editor.org/rfc/rfc2104)
- [NIST SP 800-38D: GCM 模式与 nonce 要求](https://csrc.nist.gov/pubs/sp/800/38/d/final)
