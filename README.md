# batch63-go-safety-net-09

模块路径：`gsb/batch63-go-safety-net-09`
包名：`task`
实现文件：`dhcpv6_prefix_lease.go`
用例目录：`tests/`

## 题面

一批请求方在续期前缀委派时拿到互相矛盾的时长：有效时长比首选时长还短，请求方在首选时长未到就丢弃前缀；另一请求方拿别人的委派标识发起续期，改写了原委派的前缀长度；到期回收后的前缀在冷却期内又被委派给其他租户，旧请求方的报文仍指向同一前缀。需要在模块 `gsb/batch63-go-safety-net-09` 的文件 `dhcpv6_prefix_lease.go` 中实现包名 `task`、核心类型 `Dhcpv6PrefixLease` 的前缀委派策略与状态：长度集合、可用前缀登记、委派、续期、释放、到期回收、统计与快照恢复。

公开接口：NewDhcpv6PrefixLease(cfg Dhcpv6Config) *Dhcpv6PrefixLease；Config() Dhcpv6Config；SetNow(now time.Time)；AllowPrefixLength(length int) error；AddPrefix(prefix string, length int) error；RequestPrefix(requesterID string, length, preferred, valid int) (PrefixLease, error)；RenewLease(requesterID, delegationID string, length, preferred, valid int) (PrefixLease, error)；ReleaseLease(requesterID, delegationID string) error；LookupLease(delegationID string) (PrefixLease, bool)；Stats() LeaseStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 请求方标识必须非空；前缀长度必须在已登记的长度集合内，否则返回 ErrLengthNotAllowed；长度集合只接受 1 到 128 的整数。
2. 可用前缀必须非空且不重复，登记时还必须给出已在长度集合内的长度，否则返回 ErrLengthNotAllowed 或 ErrPrefixExists。
3. 委派要求首选时长大于零且有效时长不小于首选时长，否则返回 ErrInvalidRequest；有效时长等于首选时长视为合法。
4. 委派按登记顺序取第一个空闲且长度匹配的前缀；没有匹配的空闲前缀返回 ErrPrefixExhausted，并且不生成委派标识。
5. 每条委派生成唯一委派标识；同一请求方的多次委派必须使用不同委派标识，委派标识相同即视为同一条委派。
6. 委派记录请求方标识、委派标识、前缀与长度、首选时长与有效时长以及授予时刻；前缀长度在委派时确定，续期携带的长度与记录不一致返回 ErrRedelegationRequired。
7. 续期必须同时匹配请求方标识与委派标识，任一不符返回 ErrLeaseMismatch，未知委派标识返回 ErrLeaseNotFound；续期按传入时长整条更新，并把更新时刻记为当前逻辑时钟。
8. 续期同样校验有效时长不小于首选时长；校验失败不得改写原委派的任何字段。
9. 释放必须同时匹配请求方标识与委派标识；释放只作用于该委派标识对应的前缀，其他委派保持有效，释放后再次释放同一委派返回 ErrLeaseNotFound。
10. 委派在更新时刻加有效时长后到期；到期后查询不得再返回该委派，续期与释放返回 ErrLeaseExpired。
11. 到期回收的前缀进入冷却期，冷却期长度由委派策略给出，冷却期内不得委派给其他请求方，逻辑时钟推进到冷却结束之后才可再次委派；每个请求方的活动委派数受 MaxLeasesPerRequester 限制，越界返回 ErrLeaseBudget。
12. Stats 返回可用前缀数、活动委派数、到期回收数与已释放数；快照必须保留长度集合、前缀集合、各委派时长与授予时刻，恢复后按当前逻辑时钟重算到期状态，已到期的委派不得复活。

硬约束：并发的委派与释放必须原子，同一前缀在同一时刻只能出现在一条活动委派中（并发/原子）；长度集合、前缀集合、委派时长与授予时刻必须随快照往返，恢复后到期判定与释放计数保持一致（快照/恢复）；每个请求方的活动委派受上限约束，达到上限必须失败关闭（上限/预算）；前缀选取按登记顺序确定，同一状态与同一请求序列必须得到同一前缀（确定性）。

请交回：同一请求方第二次委派的委派标识差异、释放一条委派后另一条委派的可用性结论，以及到期回收后的冷却期结果。

## 运行方式

```bash
go test ./...
```
