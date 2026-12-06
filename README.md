# batch63-go-safety-other-02

模块路径：`gsb/batch63-go-safety-other-02`
包名：`task`
实现文件：`key_usage_quota_guard.go`
用例目录：`tests/`

## 题面

签名服务在一次扩容后出现两类异常：同一把密钥先被用于签名又被用于解密，累计调用量已经超过签发时承诺的额度，日志里却看不到任何拒绝；用途需要增加时，配置被直接改写，旧调用记录被覆盖，事后无法复原当时允许的用途。需要在模块 gsb/batch63-go-safety-other-02 的文件 key_usage_quota_guard.go 中实现包名 task、核心类型 KeyUsageQuotaGuard 的密钥用途与调用额度组件，把用途集合、算法与累计额度绑定到每把密钥，额度耗尽后一律硬停止。

公开接口：NewKeyUsageQuotaGuard(cfg KeyQuotaConfig) *KeyUsageQuotaGuard；Config() KeyQuotaConfig；Issue(spec KeySpec) (KeyStatus, error)；Extend(oldKeyID string, spec KeySpec) (KeyStatus, error)；Use(req UseRequest) (UseDecision, error)；Status(keyID string) (KeyStatus, error)；Audit(keyID string) ([]KeyAuditEntry, error)；Retire(keyID string) error；Stats() KeyQuotaStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 签发时密钥标识、用途集合与算法都必须非空，额度必须为正且不超过 MaxQuota；用途数受 MaxPurposesPerKey 限制，重复用途或重复密钥都拒绝。
2. 密钥签发后处于活动状态，已用为零、剩余等于额度；每次使用先校验用途与算法，再原子扣减请求额度。
3. 用途不在允许集合内时拒绝，理由为 purpose，且不扣减额度；算法与签发时不符时拒绝，理由为 algorithm，同样不扣减。
4. 请求额度超过剩余额度时整次拒绝，理由为 quota，不做部分扣减；已用达到额度后密钥进入耗尽状态，后续请求一律硬停止。
5. 耗尽后的密钥不能通过更换用途或更换算法绕开放行，拒绝理由仍为 quota，已用计数保持不变。
6. 只读或已退役密钥上的使用分别以 readonly 与 retired 拒绝，拒绝不改变已用与剩余。
7. 用途扩展必须重新签发新密钥：新密钥用途集合包含旧密钥全部用途、算法一致、标识未被占用、代数在旧密钥基础上加一；旧密钥立即进入只读并保留已用与历史。
8. 扩展失败时旧密钥必须保持原状态，不能出现旧密钥已只读而新密钥未签发的中间态。
9. 每次允许或拒绝都写入审计，序号按密钥递增；审计条数受 MaxHistoryEntries 限制，超出时只保留最近的条目，已用计数不受影响。
10. 统计给出密钥数、活动数、只读数、耗尽数、退役数与累计已用；退役只改状态，不清空计数与历史。
11. 并发使用同一密钥时，允许次数不得超过剩余额度，已用不得出现负数或超过额度。
12. 快照保留用途集合、算法、额度、已用计数、审计历史与统计；恢复不得把已消耗额度回补为零，损坏载荷返回 ErrBadSnapshot 且保持原状态。

硬约束：用途与算法校验、额度扣减必须在同一临界区完成，并发请求不能读到中间计数（原子性）；用途集合、额度与已消耗计数必须随快照往返，恢复后不得回补（快照/恢复）；每把密钥的用途数、额度上限与审计条目数都必须封顶，超限失败关闭（上限/预算）。

验收：交回一把密钥从活动到耗尽的使用记录、用途不匹配与额度耗尽两类拒绝的计数，以及扩展前后旧密钥的只读状态与新密钥的用途集合；随附检查全绿才算完成，不许改检查或按固定输入写死；快照往返和并发使用的回归请自己完成，实现只允许标准库。

## 运行方式

```bash
go test ./...
```
