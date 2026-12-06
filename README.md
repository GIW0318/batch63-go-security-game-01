# batch63-go-game-dev-05

模块路径：`gsb/batch63-go-game-dev-05`
包名：`task`
实现文件：`commission_board_reroll.go`
用例目录：`tests/`

## 题面

每日委托板在日界后出现了条目错位：锁定条目在新的一天里被重新抽取，编号对不上；重抽次数跨日后沿用了前一天的剩余次数；同一个重抽请求重复提交时又多扣了一次预算。需要在模块 gsb/batch63-go-game-dev-05 的文件 commission_board_reroll.go 中实现包名 task、核心类型 CommissionBoardReroll 的委托板刷新，负责整板代次、条目锁定、重抽预算与日界刷新。

公开接口：NewCommissionBoardReroll(cfg BoardConfig) (*CommissionBoardReroll, error)；Config() BoardConfig；Day() int；AdvanceDay() (BoardState, error)；Entry(slot int) (BoardEntry, bool)；Entries() []BoardEntry；Lock(slot int) (BoardEntry, error)；Unlock(slot int) (BoardEntry, error)；Reroll(req RerollRequest) (RerollResult, error)；RerollBatch(reqs []RerollRequest) ([]RerollResult, error)；Stats() BoardStats；SaveState() ([]byte, error)；LoadState(data []byte) error。

需要落地的行为：
1. 整板条目数、单日重抽次数、锁定条数上限必须为正，锁定上限不得超过整板条目数；配置不合法时构造返回 ErrInvalidConfig。
2. 初始为第一日、第一代，槽位从一开始连续编号，每个槽位条目标识唯一，锁定数为零，剩余重抽次数等于单日上限。
3. Lock 把指定槽位条目标为锁定，重复锁定同一槽位视为成功；锁定数达到上限返回 ErrLockLimit，未知槽位返回 ErrSlotNotFound，两者都不改变锁定标记。
4. Unlock 取消锁定，未锁定条目取消视为成功，未知槽位返回 ErrSlotNotFound；锁定与取消锁定都不消耗重抽次数，重抽次数耗尽后仍然允许。
5. Reroll 只替换未锁定条目，锁定条目保持原槽位与原条目标识；每次成功重抽推进一代、剩余重抽次数减一，并返回本次换上的新条目。
6. 重抽要么替换全部未锁定条目并推进代次，要么整板完全不变；剩余重抽次数为零时返回 ErrRerollBudget，锁定标记、条目与计数都不变。
7. 同一重抽请求号只推进一次代次，重复提交返回首次结果且不再扣减重抽次数；请求号为空的请求返回 ErrInvalidRequest。
8. RerollBatch 按请求号升序逐条裁决，结果也按请求号升序返回；被重抽预算拒绝的请求在结果里标记为拒绝，不再扣减次数；批内出现重复请求号或空批时整批拒绝，返回 ErrInvalidRequest 且不改变委托板。
9. AdvanceDay 推进到下一日并整板换新代：未锁定条目重新抽取，锁定条目保留原槽位与原标识进入新代，剩余重抽次数重置为单日上限；日号与代次同时加一。
10. 日界与重抽请求同帧到达时，先结算日界再结算重抽；日界之后的重抽使用新一日的次数，不沿用前一日剩余。
11. Entry 按槽位返回条目，Entries 按槽位升序返回整板；Stats 汇总日号、代次、锁定数、剩余重抽次数、累计重抽次数与已推进的日界数。
12. SaveState 与 LoadState 保留日号、代次、条目、锁定标记、重抽次数与累计计数；无法识别的载荷返回 ErrBadSnapshot 并保持现状。

硬约束：一次重抽要么替换全部未锁定条目并推进代次，要么整板不变；同一重抽请求号只推进一次，同帧多个请求按请求号升序逐次扣预算；整板条目数、锁定条数、单日重抽次数都是硬上限；锁定条目在任何重抽与日界之后都保持原槽位与原标识，不得重新抽取。

请交回重抽后未锁定条目的替换结果、日界前后的重抽次数，以及锁定条目跨代之后的标识对照。

## 运行方式

```bash
go test ./...
```
