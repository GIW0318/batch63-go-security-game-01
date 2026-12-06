# batch63-go-safety-net-10

模块路径：`gsb/batch63-go-safety-net-10`
包名：`task`
实现文件：`mptcp_subflow_admission.go`
用例目录：`tests/`

## 题面

新子流加入一条已建立的多路径连接时出现三类越界：子流自带一份独立密钥也能通过，主密钥没有参与核验；同一地址与端口组合被重复加入，接收侧把两份数据流叠加到同一条路径；令牌核验失败的子流仍被当成单路径继续承载数据，审计记录里的活动子流数与实际不符。需要在模块 `gsb/batch63-go-safety-net-10` 的文件 `mptcp_subflow_admission.go` 中实现包名 `task`、核心类型 `MptcpSubflowAdmission` 的子流准入策略：主连接登记、加入令牌派生、子流核验、地址集合维护、主密钥更换、统计与快照恢复。

公开接口：NewMptcpSubflowAdmission(cfg MptcpConfig) *MptcpSubflowAdmission；Config() MptcpConfig；OpenConnection(connID string, family int) (MptcpConnection, error)；CloseConnection(connID string) error；DeriveJoinToken(masterKey, connID, address string, port int) string；JoinSubflow(req MptcpJoinRequest) (MptcpSubflow, error)；RotateMasterKey(connID string) (MptcpConnection, error)；Connection(connID string) (MptcpConnection, bool)；Subflow(connID, address string, port int) (MptcpSubflow, bool)；CloseSubflow(connID, address string, port int) error；Stats() MptcpStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 连接标识必须非空，地址族只能是 4 或 6，否则返回 ErrInvalidRequest；重复登记同一连接返回 ErrConnectionExists，未知或已关闭连接返回 ErrConnectionNotFound。
2. 新连接的主密钥由连接标识与代际派生，代际从 1 开始；同一连接标识在同一代际下派生出的主密钥必须稳定。
3. DeriveJoinToken 以主密钥、连接标识、地址与端口为输入，输出稳定的加入令牌；任一输入变化都必须得到不同令牌，令牌不得为空。
4. 加入子流要求地址非空、端口为正，否则返回 ErrInvalidRequest；子流声明的地址族必须与主连接一致，否则返回 ErrAddressFamilyMismatch，即使令牌正确也不得加入。
5. 令牌必须等于用当前主密钥派生的加入令牌，不符返回 ErrTokenMismatch；不得用子流自报的密钥替代主密钥。
6. 令牌核验失败不得回退为单路径承载该子流数据：子流不进入地址集合，活动子流数不变，拒绝次数加一。
7. 同一连接内地址与端口组合只能加入一次，重复加入返回 ErrSubflowExists；子流关闭后该组合仍视为已使用，不能再次加入。
8. 每条连接的活动子流数受 MaxSubflowsPerConnection 限制，越界返回 ErrSubflowBudget，并且不占用地址组合。
9. CloseSubflow 关闭已加入子流并把活动数减一，未知组合返回 ErrSubflowNotFound；CloseConnection 关闭连接并连带关闭其活动子流，之后加入返回 ErrConnectionNotFound。
10. RotateMasterKey 使代际加一并返回新主密钥；旧代际派生的令牌此后不得再加入子流；被拒绝的子流再次请求时必须按新请求重新核验，不得沿用上次结论。
11. Stats 返回连接数、活动子流数、拒绝次数与已关闭连接数；被拒绝的加入不得改变连接的主密钥、代际或地址集合。
12. 快照必须保留主密钥、代际、活动子流、已关闭子流的地址组合与拒绝计数；恢复后继续拒绝已用地址组合，旧令牌仍不得加入，主密钥与代际必须与恢复前一致。

硬约束：同一地址与端口的并发加入只能成功一次，拒绝计数按请求原子累加（并发/原子）；主密钥、代际、地址集合与拒绝计数必须随快照往返，恢复后已用地址组合与旧令牌仍被拒绝（快照/恢复）；每条连接的活动子流数受上限约束，达到上限必须失败关闭（上限/预算）；令牌只由主密钥与连接、地址、端口决定，同一输入必须得到同一令牌（确定性）。

请交回：地址族与主连接不一致时的加入结论、主密钥更换后旧令牌的核验结果，以及被拒绝子流再次请求时的重新核验结论。

## 运行方式

```bash
go test ./...
```
