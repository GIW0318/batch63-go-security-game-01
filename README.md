# batch63-go-safety-sys-13

模块路径：`gsb/batch63-go-safety-sys-13`
包名：`task`
实现文件：`kptr_format_policy_guard.go`
用例目录：`tests/`

## 题面

内核地址在一次日志里以明文出现过，之后同一个指针对外却给出了另一个字符串；策略强度收紧以后，普通请求仍然拿到明文；两台机器上同一指针的哈希可以直接对照，暴露出跨启动的关联。范围是 gsb/batch63-go-safety-sys-13 的 kptr_format_policy_guard.go，包名 task，核心类型 KptrFormatPolicyGuard，负责每启动盐、策略强度、指针输出模式选择、格式化计数与快照恢复。

公开接口：NewKptrFormatPolicyGuard(bootSalt string, cfg KptrConfig) *KptrFormatPolicyGuard；Config() KptrConfig；BootSalt() string；Strength() PolicyStrength；Tighten(to PolicyStrength) error；Hide(pointer uint64) error；IsHidden(pointer uint64) bool；ModeFor(req FormatRequest) OutputMode；Format(req FormatRequest) (FormatResult, error)；HashOf(pointer uint64) string；Stats() KptrStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 策略强度只有宽松、受限、严格三档，初始为宽松；Tighten 只接受这三档，其他取值返回 ErrInvalidStrength；目标低于当前强度返回 ErrStrengthRelax；目标与当前相同视为成功且不改变状态。
2. 输出模式判定顺序固定：被 Hide 标记的指针一律隐藏，与强度和特权无关；否则请求要求明文、调用者特权级别足够且当前强度允许时才输出明文；其余情况输出哈希。
3. 三种输出长度都固定为 16 个字符：明文与哈希是小写十六进制，隐藏是固定的占位字符串；任何输出都不携带指针位宽或栈位置等额外信息。
4. 同一次启动内，同一指针的哈希必须稳定：重复格式化、HashOf 取得的值与 Format 返回的哈希完全一致。
5. 盐在构造时确定，长度超过 MaxSaltLength 时按字节截断，BootSalt 返回实际生效的盐；MaxSaltLength 非正表示不截断；不同盐下同一指针的哈希不得相同。
6. HashOf 只计算哈希，不消耗格式化次数，也不改变任何计数。
7. ModeFor 只做模式判定，不渲染、不计数、不校验调用预算，返回的必须是 Format 在同样状态与请求下会采用的模式。
8. 每次 Format 计入本次启动的格式化次数，达到 MaxFormatCalls 后返回隐藏占位并把拒绝计数加一，不返回错误；MaxFormatCalls 非正表示不限。
9. Format 要求请求上下文非空且长度不超过 MaxContextLength，特权级别不得为负，否则返回 ErrInvalidRequest 并返回隐藏占位；上下文只用于审计记录，不参与哈希计算。
10. 宽松强度下特权级别不低于 1 即可拿到明文；受限强度下只有级别不低于 2 的调用者可以拿到明文；严格强度下任何级别都只得到哈希，不设明文例外。
11. Stats 返回强度、盐长度、隐藏标记数、格式化、明文、哈希、隐藏与拒绝计数；快照保留生效盐、强度、隐藏指针集合与全部计数，恢复后的强度不得低于恢复前的当前强度，否则返回 ErrStrengthRelax 且状态不变。
12. Restore 对空载荷、无法识别或计数自相矛盾的载荷返回 ErrBadSnapshot 且现有状态不变；恢复出来的盐、强度与隐藏集合必须能直接支撑后续格式化。

硬约束：策略强度读取与输出模式选择必须在同一临界区内完成，收紧之后到达的请求不得再走明文路径（并发/原子）；同一启动内强度只允许收紧，快照也不能让强度回退（单调）；盐长度、上下文长度、输出长度与每启动格式化次数全部封顶（上限/预算）；同盐同指针的哈希必须确定，输出只由这几个输入决定（确定性）。

请交回收紧前后的模式判定记录、同一指针在两次启动下的哈希差异，以及格式化次数耗尽后的返回模式。

## 运行方式

```bash
go test ./...
```
