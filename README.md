# batch63-go-safety-auth-11

模块路径：`gsb/batch63-go-safety-auth-11`
包名：`task`
实现文件：`sasl_bearer_exchange.go`
用例目录：`tests/`

## 题面

邮件收取端在更换接入主机后接连出现异常：同一份初始应答被反复提交仍然通过，接入方把端口写成另一个值也能拿到批准；而凭据无效时，返回的挑战里又夹带了摘要片段，排查时无法确认失败来自端口还是服务名。这让认证结果不再可信，重放也无法被识别。需要在模块 `gsb/batch63-go-safety-auth-11` 的文件 `sasl_bearer_exchange.go` 中实现包名 `task`、核心类型 `SaslBearerExchange` 的承载令牌交换：登记承载凭据、核对主机端口与服务名绑定、识别重放、输出统一挑战，并提供状态与快照能力。

公开接口：NewSaslBearerExchange(cfg SaslConfig) *SaslBearerExchange；Config() SaslConfig；Digest(token string) string；RegisterCredential(subject, token, host string, port int, services []string) error；RevokeCredential(token string) error；Lookup(token string) (CredentialBinding, bool)；Begin(req ExchangeRequest) (Approval, Challenge, error)；Stats() ExchangeStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 登记凭据时主体、承载凭据、主机都必须非空，主机为空必须拒绝，不得按本地主机名补齐；端口必须在 1 到 65535 之间；服务名集合不得为空或含空项；违反任一项返回 ErrInvalidRequest。
2. 同一凭据摘要重复登记返回 ErrCredentialExists；撤销未知凭据返回 ErrCredentialNotFound，重复撤销已撤销的凭据视为成功。
3. 凭据只保存摘要；Digest 返回十六进制摘要，同一凭据多次调用一致，不同凭据不同。
4. Begin 每次先推进交换序号，再按初始应答摘要查找登记项；出示时主机或服务名为空、端口越界返回 ErrInvalidRequest；找不到、绑定不符或凭据已撤销都返回 ErrAuthRejected，并回传同一份挑战。
5. 成功时批准携带主体、主机、端口、服务名与凭据摘要，挑战取零值；失败的挑战机制名固定为 XOAUTH2、状态固定为 challenge，字段集合固定；无论失败来自未知凭据、主机不符、端口不符还是服务名不符，字段名称与取值完全一致，且不得包含凭据片段或摘要。
6. 绑定核对要求主机、端口与服务名三者都匹配登记值；服务名必须在登记集合内，凭据有效但服务名不在集合内同样失败，不能只核对主机与端口。
7. 绑定失败不得产生批准，也不得写入任何登记或窗口状态。
8. 同一初始应答摘要在一个窗口内只能出现一次：窗口为 N 时，本次序号与上次出现的序号之差不大于 N 即判为重放，返回 ErrAuthRejected；窗口非正按 1 处理。
9. 窗口外的再次出现按正常交换处理，但必须重新完成绑定与凭据校验；被拒绝的交换计入拒绝并推进序号。
10. Lookup 返回主体、主机、端口、服务名集合与撤销标记，服务名集合是副本；Stats 返回交换、批准、拒绝、重放与凭据计数，重放同时计入拒绝。
11. 快照必须保留凭据摘要、绑定三元组、服务名集合、撤销标记、窗口内的摘要记录以及交换、拒绝与重放计数；恢复后同一初始应答仍按重放拒绝，窗口大小沿用快照值；Restore 收到空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：同一凭据的并发 Begin 只能产生一次批准，其余必须按重放拒绝（并发/原子）；窗口记录、撤销标记与服务名集合必须随快照往返，恢复后不得重新放行已记录的重放（快照/恢复）；重放窗口本身是有限预算，同一摘要在窗口外可以再次出现（上限/预算）；批准与拒绝只由登记项和请求三元组决定，不受调用顺序影响（确定性）。

请交回同一初始应答重复提交前后的批准与拒绝计数、主机/端口/服务名三类不符时挑战字段的比对结果，以及快照恢复后重放记录是否仍然生效。

## 运行方式

```bash
go test ./...
```
