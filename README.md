# batch63-go-safety-net-14

模块路径：`gsb/batch63-go-safety-net-14`
包名：`task`
实现文件：`reverse_tunnel_reservation_guard.go`
用例目录：`tests/`

## 题面

反向隧道服务在保留名被释放后仍把入站连接路由到旧会话；两个发起方同时申请同一名称时都拿到了可用凭据；同一个注册凭据被重复使用时又生成了第二个会话，旧会话还没有排空就被新会话顶替。范围是 gsb/batch63-go-safety-net-14 的 reverse_tunnel_reservation_guard.go，包名 task，核心类型 ReverseTunnelReservationGuard，负责保留名登记、凭据绑定、会话激活与入站路由，作为反向隧道接入认证与会话防护的一部分。

公开接口：NewReverseTunnelReservationGuard(cfg TunnelConfig) *ReverseTunnelReservationGuard；Config() TunnelConfig；SetNow(now time.Time)；RequestReservation(peerID, name, assertion string) (Credential, error)；ActivateSession(token string) (SessionInfo, error)；CloseSession(peerID, sessionID string) error；ReleaseReservation(peerID, name string) error；Route(name string) (SessionInfo, error)；LookupReservation(name string) (Reservation, bool)；Stats() TunnelStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 名称按去尾点并转小写归一；对端标识、名称与断言都必须非空，名称长度受上限约束，否则返回 ErrInvalidRequest；保留时长非正或校验器缺失返回 ErrInvalidConfig。
2. 断言由 AssertionVerifier 校验，校验失败返回 ErrAssertionRejected 并计入拒绝次数；通过后签发一次性注册凭据，凭据绑定对端标识、归一名称与代际，并携带与保留期一致的到期时刻。
3. 保留名同一时刻只属于一个对端：他人申请已保留名称返回 ErrNameReserved，错误信息不得泄露占用者身份；同一对端重复申请按同一名称继续签发新代际凭据。
4. 每对端保留名数受上限约束，超限返回 ErrNameLimit；保留期从最近一次申请起算，到期后名称可被任何对端重新申请，代际继续递增而不回退。
5. ActivateSession 消费凭据并创建会话；同一凭据重复激活幂等返回首次会话标识，不创建第二个会话，也不替换当前会话。
6. 未知凭据返回 ErrCredentialNotFound，已过期的凭据返回 ErrCredentialExpired；保留名过期后激活返回 ErrReservationExpired。
7. 同名已有活动会话时，新凭据激活会接管路由并把旧会话置为被接管；活动会话数受每对端上限约束，超限返回 ErrSessionLimit 且不消费凭据、不改变保留状态。
8. CloseSession 只结束会话，保留名回到已保留状态并可在保留期内再次申请凭据激活；重复关闭同一会话视为成功，未知会话返回 ErrSessionNotFound。
9. ReleaseReservation 只允许归属对端调用，他人调用返回 ErrNotOwner；释放会结束活动会话并清除该名称的全部凭据记录，重复释放或未知名称返回 ErrReservationNotFound。
10. Route 只把入站连接路由到活动会话；名称已保留但没有活动会话返回 ErrNoActiveSession，已过期返回 ErrReservationExpired，未知名称返回 ErrReservationNotFound。
11. 保留期内发起方断线重连仍沿用原保留名与当前代际，直到保留期结束或显式释放；旧会话尚未排空时新会话接管，路由切换点以激活提交时刻为准。
12. 快照必须保留名称归属、代际、到期时刻、会话状态与已消费凭据的首次结果；恢复后同一凭据再次激活仍返回首次会话标识，且过期判定使用恢复后的时钟。

硬约束：保留名占用、凭据消费与会话激活必须在同一临界区提交（并发/原子）；同一凭据重复激活幂等且不产生第二会话（幂等/顺序）；每对端保留名数、保留时长与活动会话数封顶（上限/预算）。

请交回同一凭据两次激活得到的会话标识、保留期到期前后的 Route 结论，以及释放后名称再次申请的代际。

## 运行方式

```bash
go test ./...
```
