# batch63-go-game-dev-14

模块路径：`gsb/batch63-go-game-dev-14`
包名：`task`
实现文件：`personal_loot_generator.go`
用例目录：`tests/`

## 题面

击杀结算后队友能拾取他人的个人掉落，开启队伍共享时每人仍各得一份且归属为空，未拾取的个人结果在保留期内被提前转成共享条目，同一次击杀还被重复结算了两次。模块 gsb/batch63-go-game-dev-14 的文件 personal_loot_generator.go 以包名 task 实现核心类型 PersonalLootGenerator：每个合格参与者按自己的掉落流独立生成结果，结果只对该参与者可见可拾取；开启队伍共享时改为全队只生成一份共享条目并由拾取者写入归属，未拾取的个人结果保留有限帧后回收。

公开接口：NewPersonalLootGenerator(cfg LootConfig) *PersonalLootGenerator；Config() LootConfig；SetTeamShare(on bool)；TeamShare() bool；Enroll(participantID string) error；FeedStream(participantID string, items []LootItem) error；FeedSharedStream(items []LootItem) error；ResolveKill(killID string, frame int64, participants []string) ([]LootEntry, error)；Claim(entryID, participantID string, frame int64) (LootEntry, error)；Visible(participantID string) []LootEntry；Entry(entryID string) (LootEntry, bool)；AdvanceFrame(frame int64) (int, error)；Stats() LootStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 参与者标识为空白时 Enroll 返回 ErrInvalidRequest，重复登记视为成功；向未登记参与者写入个人掉落流返回 ErrUnknownParticipant；条目标识为空或数量非正返回 ErrInvalidRequest。
2. 个人模式下一次击杀为每个参与者各生成一份条目，按参与者标识全序排列；个人条目号写为 <击杀编号>#p:<参与者标识>，归属为本人。
3. 同一次击杀编号只结算一次，重复结算返回 ErrKillResolved，不生成新条目也不推进任何掉落流。
4. 参与者列表出现重复标识返回 ErrInvalidRequest，含未登记标识返回 ErrUnknownParticipant，条目数超过单次击杀上限返回 ErrEntryBudget；这些情况都不生成条目。
5. 任一参与者个人掉落流为空时整次击杀失败并返回 ErrStreamEmpty，全部掉落流都不推进；补齐后才可重新结算同一击杀编号。
6. 个人条目只出现在本人的可见列表中，拾取时写入拾取者与拾取帧；队友拾取他人个人条目被拒且条目保留。
7. 开启队伍共享后，一次击杀只从共享流取一件生成唯一的队伍共享条目，共享条目号写为 <击杀编号>#shared，归属为空，由实际拾取者写入；开关状态以结算帧调用时的值为准，结算过程中切换不影响本次结果。
8. 共享条目可被该次击杀的任一参与者拾取；已拾取条目再次拾取返回 ErrAlreadyClaimed，未知条目返回 ErrEntryNotFound。
9. 共享条目上限按未拾取的共享条目计数，达到上限返回 ErrSharedBudget 且不生成任何条目；拾取后释放名额。
10. 未拾取的个人结果在保留期到达时由帧推进回收，回收只作用于个人条目且不转成共享条目；已拾取条目与共享条目不参与回收，帧号为负返回 ErrInvalidRequest。
11. 快照保留个人掉落流、共享流、全部条目、已结算击杀编号与共享开关；恢复后可见列表、统计与已拾取状态一致。Restore 拒绝空载荷、无法解析或条目与击杀对不上的快照，返回 ErrBadSnapshot 且现有内容不变。

硬约束：一次击杀要么为全部参与者生成结果要么都不生成（原子性）；同一击杀编号只结算一次，多份个人结果按参与者标识全序生成（幂等/顺序）；单次击杀条目、共享条目与未拾取保留期都受预算约束（上限/预算）；共享开关以结算帧状态为准（确定性/帧序）。

请交回共享开启时的条目数与归属写入结果、个人条目的可见范围，以及保留期到达后的回收计数；以本地可见用例全部通过为交付口径，不得改动用例或按固定输入写死。

## 运行方式

```bash
go test ./...
```
