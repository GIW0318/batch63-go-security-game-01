# batch63-go-safety-auth-08

模块路径：`gsb/batch63-go-safety-auth-08`
包名：`task`
实现文件：`spnego_mechanism_negotiation.go`
用例目录：`tests/`

## 题面

机制协商在部分对端上出现异常：回执里把已经排除的机制又加了回来，协商仍然继续；首选机制被去掉之后，对端提交的乐观令牌照样被接受并直接完成；同一轮令牌同时带着完成与继续两个标记也没有被拒。链路记录里只剩最终机制，看不出候选集是否单调收窄、乐观令牌是否仍然有效。候选集在每轮之后只应缩小，首选项的去留必须有明确结论。需要在模块 `gsb/batch63-go-safety-auth-08` 的文件 `spnego_mechanism_negotiation.go` 中实现包名 `task`、核心类型 `SpnegoMechanismNegotiation` 的机制协商：候选登记、逐轮收窄、乐观令牌、完成裁决与轮次上限。

公开接口：NewSpnegoMechanismNegotiation(cfg NegotiationConfig) *SpnegoMechanismNegotiation；Config() NegotiationConfig；Start(preferred string, candidates []string) (NegotiationToken, error)；Accept(peer NegotiationToken) (NegotiationToken, error)；Candidates() []string；Selected() (string, bool)；Round() int；Done() bool；LastToken() (NegotiationToken, bool)；Stats() NegotiationStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 启动要求首选非空、候选表非空且无重复，首选必须在候选表内，否则返回 ErrInvalidRequest；重复启动返回 ErrAlreadyStarted。
2. 候选表规范化时把首选移到首位，其余保持原有先后；初始令牌轮次为 1，携带规范化候选表与首选乐观令牌，并置继续标记。
3. 处理对端令牌要求协商已启动，未启动返回 ErrNotStarted，轮次必须等于当前轮次，超前、落后或重复提交同一轮次都返回 ErrRoundOutOfOrder。
4. 对端令牌出现初始集合之外的机制返回 ErrMechanismWidened，候选集不得并入新机制。
5. 收窄只保留当前候选与对端候选的交集并沿用当前顺序；交集为空返回 ErrNoCommonMechanism。
6. 对端提交空机制列表时整轮失败，不得按本地默认机制继续。
7. 同一令牌同时带完成与继续标记返回 ErrContradictoryFlags，不得择一执行。
8. 乐观令牌只对首选机制有效：首选仍在交集中时可直接完成；首选已被排除仍提交乐观令牌返回 ErrOptimisticExcluded，并回到重新协商。
9. 带完成标记时，交集只剩一个机制可直接选定并完成；交集仍有多个且没有有效乐观令牌返回 ErrAmbiguousCommit；完成标记必须基于交集内仍然存活的机制，不能选定已排除的机制。
10. 已选机制在后续轮次被对端换成另一个返回 ErrMechanismReplaced，不能静默改用新机制；完成后再提交返回 ErrAlreadyComplete。
11. 轮次超过 MaxRounds 返回 ErrRoundBudget 且候选集与轮次不变；快照保留候选表、首选、已选机制、轮次与完成标记，恢复后旧轮次令牌不得再被接受；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：候选集只能单调收窄，任何一轮都不得加入初始集合之外的机制（幂等/顺序）；轮次与收窄结果必须原子推进，并发处理同一轮次只能有一个成功（并发/原子）；协商轮次有硬上限，越界失败关闭（上限/预算）；快照往返保留轮次与已选机制，恢复后不得重放旧轮次（快照/恢复）；同一轮次的处理结果只由当前候选集与令牌内容决定（确定性）。

请交回候选集逐轮收窄后的剩余机制、首选被排除时乐观令牌的处理结论，以及完成时的轮次与已选机制。

## 运行方式

```bash
go test ./...
```
