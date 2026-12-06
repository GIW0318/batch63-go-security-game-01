# batch63-go-game-dev-04

模块路径：`gsb/batch63-go-game-dev-04`
包名：`task`
实现文件：`quest_abandon_snapshot.go`
用例目录：`tests/`

## 题面

任务放弃后重新接取时，目标进度经常从零开始，或者把冻结期间产生的进度带了回来；同一放弃请求重复提交会多记一次放弃次数；已完成的任务仍然可以被放弃，奖励也被重复发放。需要在模块 gsb/batch63-go-game-dev-04 的文件 quest_abandon_snapshot.go 中实现包名 task、核心类型 QuestAbandonSnapshot 的任务放弃裁决，负责任务占位、目标进度、放弃快照与一次性奖励。

公开接口：NewQuestAbandonSnapshot(cfg QuestConfig) (*QuestAbandonSnapshot, error)；Config() QuestConfig；SetFrame(frame int)；Frame() int；Accept(req AcceptRequest) (Quest, error)；OfferProgress(ev ProgressEvent) (ProgressResult, error)；Abandon(req AbandonRequest) (AbandonResult, error)；Complete(questID string) (RewardRecord, error)；FindQuest(questID string) (Quest, bool)；Quests() []Quest；FrozenSnapshot(questID string) (AbandonSnapshot, bool)；Rewards() []RewardRecord；Stats() QuestStats；Advance(frames int) (int, error)；SaveState() ([]byte, error)；LoadState(data []byte) error。

需要落地的行为：
1. 任务占位上限、放弃次数上限、快照保留帧数、快照保留条数必须为正，单次完成奖励不得为负；配置不合法时构造返回 ErrInvalidConfig。
2. Accept 新任务要求请求号与任务标识非空，目标列表非空、目标标识唯一且需求为正；请求号或任务标识为空返回 ErrInvalidRequest，目标定义不合法返回 ErrInvalidQuest。
3. 新任务接取占用一个任务占位；占位已满返回 ErrNoSlot 且不创建任务；对进行中的任务重复接取返回当前任务，不改动进度、目标定义与接取帧。
4. OfferProgress 要求事件标识、任务标识、目标标识非空且增量大于零，否则返回 ErrInvalidProgress；未知任务返回 ErrQuestNotFound，未知目标返回 ErrObjectiveNotFound，已完成任务返回 ErrQuestCompleted。
5. 进度按事件累加并封顶在目标需求，达到需求的目标不再增长；同一事件标识在同一任务内只计一次，重复提交返回当前进度；同一帧内多笔事件按事件标识升序结算，放弃在帧末结算，先结算目标达成再结算放弃。
6. Abandon 只对进行中任务生效；同一放弃请求号只结算一次，重复提交返回首次结果且不再增加放弃次数；对已放弃任务再次放弃返回 ErrQuestNotActive。
7. 放弃把全部目标的当前进度冻结为只读快照，记录冻结帧与到期帧，放弃次数加一并释放任务占位；冻结与释放必须在同一步完成，任一目标无法冻结则任务保持进行中。
8. 任务一旦完成不可放弃，返回 ErrQuestCompleted；放弃失败时任务保持进行中，占位、进度与放弃次数都不改变。
9. 重新接取已放弃任务时，若快照仍在保留期内且放弃次数未达上限，按快照恢复各目标进度并重新占用占位，忽略请求里携带的目标定义；进度不得超过快照。
10. 放弃次数达到上限后该任务不再接受接取，返回 ErrAbandonLimit 并保持已放弃；快照保留条数达到上限时先移除最早到期的快照腾位，没有可移除的到期快照则放弃返回 ErrSnapshotBudget 并保持进行中。
11. Advance 逐帧推进且不接受负帧；冻结期间产生的同目标事件全部丢弃且不补记；快照到期后重新接取从零开始；丢弃与到期都不写入目标进度，也不改写放弃次数。
12. Complete 要求全部目标达到需求，否则返回 ErrObjectiveIncomplete；完成后发放一次性奖励，重复完成返回同一份奖励记录；Stats 汇总进行中、已放弃、已完成、空闲占位、快照与奖励数；FindQuest、Quests、FrozenSnapshot 与 Rewards 返回当前对象；SaveState 与 LoadState 保留全部状态，无法识别的载荷返回 ErrBadSnapshot 且保持现状。

硬约束：放弃在同一步冻结全部目标并释放占位，失败时不得留下半冻结状态；同一放弃请求号与同一进度事件号都必须幂等；同帧事件按事件标识升序、先达成后放弃，顺序固定；任务占位、放弃次数、快照条数与快照保留帧数都是硬上限。

请交回放弃时的冻结进度、重新接取后的目标进度，以及放弃次数达到上限后的接取结论。

## 运行方式

```bash
go test ./...
```
