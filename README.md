# batch63-go-safety-auth-09

模块路径：`gsb/batch63-go-safety-auth-09`
包名：`task`
实现文件：`ws_trust_request_ledger.go`
用例目录：`tests/`

## 题面

安全令牌请求在目标服务切换后出现异常：续期时把目标服务换成另一个，系统仍然按新的目标服务签发了下一代令牌；请求被取消后再次续期，又拿到一张可用令牌；同一请求编号带着不同熵材料提交，系统取了其中一份继续。记录里只剩最后一次签发，看不出目标范围是否被放大、熵证明是否被重复使用。请求链上的每一代都应能追溯到同一条记录。需要在模块 `gsb/batch63-go-safety-auth-09` 的文件 `ws_trust_request_ledger.go` 中实现包名 `task`、核心类型 `WsTrustRequestLedger` 的请求记录：服务登记、令牌签发、续期、取消、校验与代际推进。

公开接口：NewWsTrustRequestLedger(cfg TrustConfig) *WsTrustRequestLedger；Config() TrustConfig；SetNow(now time.Time)；RegisterService(serviceID string) error；RequestToken(req TokenRequest) (TokenGrant, error)；Renew(requestID string, req RenewRequest) (TokenGrant, error)；Cancel(requestID string) (int, error)；ValidateToken(grantID string) (TokenGrant, error)；Lookup(requestID string) (RequestRecord, bool)；Stats() TrustStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 目标服务登记要求标识非空，否则返回 ErrInvalidRequest；重复登记返回 ErrServiceExists。
2. 首次签发要求请求编号、主体、目标服务与熵证明都非空；目标服务必须已登记，未知服务返回 ErrServiceNotFound。
3. 熵证明只能消费一次：同一证明用于第二次签发或续期返回 ErrEntropyReused，被拒绝的请求不消耗证明。
4. 请求编号幂等：编号相同且主体、目标、熵证明都相同返回原授予且不新增计数；编号相同但主体、目标或熵证明不同返回 ErrRequestConflict。
5. 首次签发的代际为 1，带签发时刻与按 TokenTTL 计算的到期时刻，状态可用。
6. 续期要求请求存在且未取消，未知请求返回 ErrRequestNotFound；只能沿用原主体与原目标服务，任一项不同返回 ErrScopeExpanded 且原授予不变。
7. 续期必须携带新的熵证明，重复证明返回 ErrEntropyReused；续期次数已达 MaxRenewals 时再次续期返回 ErrRenewalBudget，最近一代保持可用。
8. 每次成功续期把代际加一并把旧代际授予转为不可用，新授予的到期时刻按当前注入时钟重新计算。
9. 取消把整条请求链上的授予全部转为不可用，返回链上授予总数；未知请求返回 ErrRequestNotFound；重复取消返回 0；链上每一代都保留请求编号，恢复后仍可追溯。
10. 校验对未知授予返回 ErrGrantNotFound，对已取消或已被新代际取代的授予返回 ErrGrantRevoked，对已到期授予返回 ErrGrantExpired。
11. 快照保留服务、请求记录、授予链、已用熵证明与代际；恢复后已取消授予不得重新可用，已用熵证明也不得再次签发；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：同一熵证明的并发使用只能有一次签发成功，其余必须失败（并发/原子）；代际只增不减，旧代际授予在续期成功的同一步转为不可用（顺序/原子）；续期次数有硬上限，越界失败关闭且不影响最近一代（上限/预算）；快照往返保留取消标记、代际与已用证明，恢复后不得复活旧授予（快照/恢复）。

请交回续期换目标与取消后续期的拒绝结论、并发使用同一熵证明时的成功次数，以及恢复后已用熵证明的签发结果。

## 运行方式

```bash
go test ./...
```
