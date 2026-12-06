# batch63-go-safety-auth-06

模块路径：`gsb/batch63-go-safety-auth-06`
包名：`task`
实现文件：`pkinit_certificate_exchange.go`
用例目录：`tests/`

## 题面

证书初始认证在新旧服务切换后出现两类异常：同一把一次性协商公钥在三十分钟内被重复提交，每次都被当成新请求签发了凭据；另一路请求里证书主体与声明主体对不上，系统没有拒绝，而是按证书主体静默改写后放行。链路记录里只剩签发成功，看不出请求有没有通过证书链、主体映射与新鲜度核对。需要在模块 `gsb/batch63-go-safety-auth-06` 的文件 `pkinit_certificate_exchange.go` 中实现包名 `task`、核心类型 `PkinitCertificateExchange` 的证书初始认证交换：信任锚登记、证书登记、主体映射、协商公钥去重、凭据签发与撤销。

公开接口：NewPkinitCertificateExchange(cfg PkinitConfig) *PkinitCertificateExchange；Config() PkinitConfig；SetNow(now time.Time)；RegisterTrustAnchor(anchor TrustAnchor) error；RegisterCertificate(cert Certificate) error；AddSubjectRule(rule SubjectRule) error；ResolveSubject(certSubject string) (string, error)；Submit(req PkinitRequest) (PkinitGrant, error)；Lookup(requestID string) (PkinitGrant, bool)；Revoke(grantID string) error；Stats() PkinitStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 信任锚的标识与主体都必须非空，否则返回 ErrInvalidRequest；重复标识返回 ErrAnchorExists。证书登记要求指纹、主体、签发者与起止时刻齐全，重复指纹返回 ErrCertificateExists；链中出现未登记证书返回 ErrCertificateUnknown。
2. 证书链从叶子逐级链到已登记的信任锚；链为空、签发者与上一级主体断开或末级没有锚定都返回 ErrChainUntrusted；链中任一证书在当前时刻已过期返回 ErrChainExpired，整单失败且不留下签发记录。
3. 映射规则的证书主体与身份都非空，否则返回 ErrInvalidRequest；主体映射按登记规则产生唯一身份；同一证书主体重复登记相同身份视为成功，登记成不同身份返回 ErrSubjectMappingConflict；没有规则命中返回 ErrSubjectUnmapped。
4. 请求声明的身份必须与映射结果一致，不一致整单拒绝，不得拿证书主体覆盖声明后继续。
5. 协商公钥必须声明参数组并携带材料；参数组不在允许集合内或材料长度低于最短长度都整单拒绝，不得换成更弱参数继续。
6. 签发前核对协商公钥材料是否在重放窗口内出现过；出现过返回 ErrKeyReplayed，窗口滑过后同一材料可以重新参与一次签发。
7. 证书链通过但叶子证书用途不含发起方认证时整单拒绝。
8. 请求编号、声明身份、证书链与协商公钥材料任一项为空返回 ErrInvalidRequest；请求编号再次出现时，主体与协商公钥都相同就返回原凭据且不新增计数；主体或协商公钥不同返回 ErrRequestConflict。
9. 有效签发返回带凭据编号、请求编号、身份、签发时刻与到期时刻的授予记录；同一请求的凭据编号与签发时刻保持稳定。
10. 撤销只作用于已签发凭据，未知凭据返回 ErrGrantNotFound；撤销后查询仍能看到记录但不可用，再次撤销返回 ErrGrantRevoked。
11. 快照保留信任锚、证书、映射规则、窗口内材料、凭据与撤销标记；恢复后已撤销凭据不得重新可用，窗口内已用材料也不得再次签发；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：同一请求编号的并发提交只能产生一张凭据，其余调用拿到同一张凭据（并发/原子）；重放窗口按注入时钟推进，窗口内同一协商公钥只能签发一次（幂等/顺序）；撤销与计数在同一步完成，撤销后不得再出现可用记录（并发/原子）；快照往返保留窗口进度与撤销标记，恢复后不得回到窗口起点（快照/恢复）。

请交回重复协商公钥在窗口内外的签发结论、被撤销凭据在恢复后的可用状态，以及同一请求编号并发提交时产生的凭据数量。

## 运行方式

```bash
go test ./...
```
