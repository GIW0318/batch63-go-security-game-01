# batch63-go-safety-auth-13

模块路径：`gsb/batch63-go-safety-auth-13`
包名：`task`
实现文件：`token_channel_binding.go`
用例目录：`tests/`

## 题面

通道绑定标识在令牌出示时没有随通道重新导出：令牌换到另一条通道仍被接受，强制绑定策略下不带绑定头也能回退成普通令牌，通道重新打开后旧摘要继续有效。这些现象说明出示时的校验只看了令牌自身携带的值，而没有回到当前通道重新导出材料，一旦通道被替换，令牌就失去了与具体通道的对应关系。

需要在模块 `gsb/batch63-go-safety-auth-13` 的文件 `token_channel_binding.go` 中实现包名 `task`、核心类型 `TokenChannelBinding` 的通道绑定：登记通道与导出材料、维护通道代数、按算法导出摘要、签发票据、核验绑定头、撤销与快照。

公开接口：NewTokenChannelBinding(cfg ChannelBindingConfig) *TokenChannelBinding；Config() ChannelBindingConfig；OpenChannel(channelID, material string) error；ReopenChannel(channelID, material string) (int, error)；ChannelDigest(channelID, algorithm string) (string, error)；IssueToken(tokenID, subject, channelID string) (BindingToken, error)；Present(tokenID, bindingHeader string) (BindingToken, error)；RevokeToken(tokenID string) error；Lookup(tokenID string) (BindingToken, bool)；Stats() BindingStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 策略只认 required 与 optional，其他取值一律按 required 处理；算法集合为空时任何签发与出示都返回 ErrInvalidRequest。
2. 打开通道时通道标识与导出材料都必须非空，重复打开返回 ErrChannelExists；重新打开未知通道返回 ErrChannelNotFound，重新打开已有通道把代数加一并替换材料。
3. ChannelDigest 按通道当前材料与代数导出摘要；未知通道返回 ErrChannelNotFound，算法不在登记集合内返回 ErrUnknownAlgorithm；同一通道同一算法结果稳定，不同通道或不同算法结果不同。
4. 签发票据时票据标识与主体必须非空，重复票据标识返回 ErrTokenExists；强制策略下通道必须已打开，否则返回 ErrChannelNotFound。
5. 签发的票据记录首个登记算法、当前通道代数与导出摘要；可选策略下通道不存在时签发未绑定票据，通道标识、摘要与代数取空值。
6. 出示时未知票据返回 ErrTokenNotFound，已撤销票据返回 ErrTokenRevoked；每次出示都计入出示次数，被拒绝的出示同时计入拒绝次数。
7. 绑定头为空时：强制策略返回 ErrBindingRequired 并拒绝，不得回退成普通票据；可选策略按普通票据接受。
8. 绑定头由算法名、冒号与十六进制摘要组成，格式不符返回 ErrInvalidRequest；算法不在登记集合内返回 ErrUnknownAlgorithm，不得按默认算法验算；算法与票据绑定的算法不同返回 ErrBindingMismatch。
9. 摘要必须由当前通道重新导出，不能采信调用方自报的值；比较不一致返回 ErrBindingMismatch。通道重新打开后材料与代数变化，旧摘要不得继续有效；票据在另一条通道上出示必须因摘要不一致被拒绝。
10. 撤销未知票据返回 ErrTokenNotFound，重复撤销已撤销票据视为成功；撤销后的票据不得再被接受；Stats 返回通道数、票据数、出示次数、接受次数与拒绝次数。
11. 快照必须保留通道材料与代数、票据的摘要与代数、撤销标记以及出示、接受与拒绝计数；恢复后同一绑定头仍然通过、已撤销票据仍然被拒；Restore 收到空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：同一票据标识的并发签发只能有一个成功，其余必须返回 ErrTokenExists（并发/原子）；通道材料、代数、票据绑定与撤销标记必须随快照往返，恢复后不得重新放行已撤销票据（快照/恢复）；撤销是幂等的（幂等/顺序）；摘要只由通道材料、代数与算法决定，不受签发顺序影响（确定性）。

请交回强制与可选两种策略下空绑定头的处理差异、同一票据在绑定通道与另一条通道上的出示结果，以及快照恢复前后导出摘要的比对。

## 运行方式

```bash
go test ./...
```
