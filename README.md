# batch63-go-game-dev-06

模块路径：`gsb/batch63-go-game-dev-06`
包名：`task`
实现文件：`timed_choice_arbiter.go`
用例目录：`tests/`

## 题面

限时对话选项在过场播放时仍在继续倒数，玩家点选与倒数归零落在同一个逻辑帧时，裁决结果取决于调用顺序而不是帧序；更严重的是，倒数耗尽后剧情走了默认分支，玩家的选择记录里却多出一条并不存在的选择。这些现象让剧情分支无法复现，回放与选择记录也对不上。需要在模块 gsb/batch63-go-game-dev-06 的文件 timed_choice_arbiter.go 中实现包名 task、核心类型 TimedChoiceArbiter 的限时选项裁决：按逻辑帧推进倒计时，只在可交互状态推进，暂停冻结与恢复续算，耗尽后走声明的默认分支。

公开接口：NewTimedChoiceArbiter(cfg TimedChoiceConfig) *TimedChoiceArbiter；Config() TimedChoiceConfig；BeginSegment(segmentID string, countdownFrames int, defaultBranch string) error；AddOption(segmentID, optionID, label string) error；Options(segmentID string) ([]TimedOption, error)；StartCountdown(segmentID string) error；Pause(segmentID string, frames int) error；Resume(segmentID string) error；SubmitChoice(segmentID, optionID, requestID string) (ChoiceOutcome, error)；AdvanceFrames(segmentID string, frames int) error；Outcome(segmentID string) (ChoiceOutcome, bool)；SegmentState(segmentID string) (TimedSegmentState, error)；EndSegment(segmentID string) error；Stats() TimedChoiceStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 段标识、默认分支非空，倒计时帧数为正；超过 MaxCountdownFrames 返回 ErrCountdownBudget，重复段返回 ErrSegmentExists，未知段返回 ErrSegmentNotFound。
2. 选项标识与显示文本非空；同段重复选项返回 ErrOptionExists；超过 MaxOptionsPerSegment 返回 ErrOptionsBudget；只有待选择状态能追加选项，否则返回 ErrNotInteractive。
3. StartCountdown 要求待选择且至少一个选项，否则返回 ErrInvalidRequest；成功后进入倒计时，剩余帧等于声明帧数；重复启动返回 ErrNotInteractive。
4. SubmitChoice 要求倒计时中、选项存在、请求号非空；未知选项返回 ErrOptionNotFound；同一请求号只结算一次，重复提交返回首次结果。
5. 选择成功后段进入已选择，之后的选择与帧推进都返回 ErrNotInteractive，统计中的玩家选择只增加一次。
6. AdvanceFrames 只接受正整数且只在倒计时中生效；推进到零时按声明的默认分支结算，结果标记为默认、不携带玩家选项，默认分支推进剧情但不写入玩家选择记录。
7. Pause 要求倒计时中且帧数为正；本次暂停帧数计入累计，累计超过 MaxPauseFrames 返回 ErrPauseBudget 且段保持倒计时、继续可推进；恢复后回到倒计时，剩余帧沿用暂停前的值，不重新计时。
8. 暂停一经受理就计入预算，提前恢复不返还；暂停期间任何帧推进都不生效。
9. EndSegment 清空未结算选项并让段结束；结束后再提交或推进返回 ErrNotInteractive，选项查询为空。
10. Outcome 只返回已结算结果；Stats 汇总段数、活动段、玩家选择、默认分支与累计暂停帧。
11. 快照保留段状态、剩余帧、已用暂停预算、选项与已结算结果；恢复后剩余帧与统计必须延续，下一次推进从原剩余帧继续。
12. Restore 拒绝空载荷与无法识别的载荷，返回 ErrBadSnapshot 且现有内容不变；倒计时归零与玩家选择同帧到达时按帧序先选择，归零结算后的选择不得覆盖默认结果。

硬约束：同一帧只能产生一个结算结果，选择与归零同帧按帧序先选择（原子/帧序）；同一请求号只结算一次，重复提交返回首次结果（幂等/顺序）；单次倒计时、同段选项数与暂停累计帧都受上限约束，超限必须失败关闭（上限/预算）。

请交回最后一帧提交与归零两种先后顺序的裁决记录、暂停预算耗尽后的段状态，以及快照往返前后的剩余帧与统计对照。随包的可见用例必须全部转绿，不允许改写用例或按固定输入硬编码；只使用标准库在本地完成。

## 运行方式

```bash
go test ./...
```
