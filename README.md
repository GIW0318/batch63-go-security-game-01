# batch63-go-game-dev-10

模块路径：`gsb/batch63-go-game-dev-10`
包名：`task`
实现文件：`late_substitution_arbiter.go`
用例目录：`tests/`

## 题面

对局中途换人在回合尚未结束时就换了人；同一名替补在同一局里被换入两次；被换出的选手在余下对局又回到场上；换人帧之后，队伍比分与个人连续表现的归属也接错了。需要在模块 gsb/batch63-go-game-dev-10 的文件 late_substitution_arbiter.go 中实现包名 task、核心类型 LateSubstitutionArbiter 的对局换人裁决：替补只在回合边界换入，每局换人名额有限，同一替补整局只换入一次，换入以换人帧为界继承队伍比分但不继承个人连续表现。

公开接口：NewLateSubstitutionArbiter(cfg SubstitutionConfig) *LateSubstitutionArbiter；Config() SubstitutionConfig；RegisterStarter(playerID, teamID string, streak int) error；RegisterSubstitute(playerID, teamID string, streak int) error；StartRound(round int, frame int) error；FinishRound(round int, frame int) error；Round() int；SubmitSubstitution(req SubstitutionRequest) (SubstitutionResult, error)；SubmitWindow(reqs []SubstitutionRequest) (WindowOutcome, error)；Player(playerID string) (PlayerState, bool)；SetTeamScore(teamID string, score int) error；TeamScore(teamID string) (int, error)；Quota(teamID string) (int, error)；Stats() SubstitutionStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 首发与替补的选手标识、队伍标识非空，连续表现分值非负；同一选手标识只能登记一次，返回 ErrPlayerExists。
2. 每队替补席人数受 MaxBenchSize 约束，超出返回 ErrBenchFull；首发不在替补席，替补不在场上。
3. StartRound 要求当前没有进行中的回合，回合号连续递增且不超过 MaxRounds，否则返回 ErrInvalidRound；重复开回合返回 ErrRoundActive。
4. FinishRound 要求存在进行中的回合且回合号匹配，否则返回 ErrInvalidRound；结束后进入换人窗口，窗口帧为本次结束帧；窗口帧与下一回合开始帧相同时，必须先结算换人再开新回合。
5. SubmitSubstitution 要求请求号、队伍、被换出者、被换入者非空且换人帧不为负；回合进行中或尚未进入窗口返回 ErrNotInWindow，换人帧早于窗口帧同样返回 ErrNotInWindow。
6. 被换出者必须在场且属于该队，否则返回 ErrPlayerNotOnField；被换入者必须在替补席且属于该队，否则返回 ErrPlayerNotOnBench；队伍不一致返回 ErrTeamMismatch。
7. 每队每局换人名额受 MaxSubstitutionsPerMatch 约束，耗尽返回 ErrQuotaExhausted；每回合每队换入人数受 MaxEntriesPerRound 约束，超出返回 ErrRoundEntryBudget。
8. 同一替补整局只能换入一次，重复换入返回 ErrSubstituteUsed；被换出者在余下对局不可再换入，即使名额仍有剩余。
9. 换入同一步完成席位转移、连续表现切分与名额扣除；被换入者的个人连续表现从换人帧起归零，队伍比分保留并随结果返回。
10. 同一请求号只结算一次，重复提交返回首次结果；SubmitWindow 按换人帧与请求号的全序处理，前一个请求造成的席位变化对后一个请求可见，被拒请求记入拒绝清单。
11. Stats 汇总首发数、替补数、在场数、成功换人数、当前回合与窗口状态；Player 返回选手角色、在场、替补、已换入、已换出与个人连续表现。
12. 快照保留选手席位、名额、回合、窗口帧、比分与已结算请求；恢复后名额与窗口延续，Restore 拒绝空载荷与无法识别的载荷，返回 ErrBadSnapshot 且现有内容不变。

硬约束：换入必须在一个步骤内完成席位转移、连续表现切分与名额扣除，任一步失败时席位不变（原子）；同一请求号只结算一次，同回合多个换人申请按换人帧与请求号全序处理（幂等/顺序）；单局名额、替补席人数与每回合换入人数都受上限约束（上限/预算）。

请交回回合中途被拒与额度耗尽两种情形的席位对照、同一请求号重放后的名额余量，以及同帧两个申请争用最后一个名额时的先后结论。

## 运行方式

```bash
go test ./...
```
