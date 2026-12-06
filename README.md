# batch63-go-safety-net-08

模块路径：`gsb/batch63-go-safety-net-08`
包名：`task`
实现文件：`ecn_feedback_arbiter.go`
用例目录：`tests/`

## 题面

一条多路径连接在按协商策略启用显式拥塞通知后出现互相矛盾的计数：只有一端声明支持时，发送侧仍把拥塞标记计入反馈，另一端拿到的计数无法对上；接收侧回传的反馈计数比上次更小，却覆盖到从未确认的字节，路径状态被改写成不可能的值；路径重置之后旧反馈仍被采信，新基准被旧计数污染，审计记录里同一路径出现两组互相矛盾的数值。需要在模块 `gsb/batch63-go-safety-net-08` 的文件 `ecn_feedback_arbiter.go` 中实现包名 `task`、核心类型 `EcnFeedbackArbiter` 的协商与反馈核验：路径登记、双侧声明、发送标记累计、反馈核验、路径重置、统计与快照恢复。

公开接口：NewEcnFeedbackArbiter(cfg EcnConfig) *EcnFeedbackArbiter；Config() EcnConfig；OpenPath(connID, pathID string) error；SetLocalSupport(connID, pathID string, supported bool) error；SetPeerSupport(connID, pathID string, supported bool) error；MarkSent(connID, pathID string, marks, bytes int) (EcnPathState, error)；AcceptFeedback(fb EcnFeedback) (EcnPathState, error)；ResetPath(connID, pathID string) (EcnPathState, error)；PathState(connID, pathID string) (EcnPathState, bool)；Stats() EcnStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 连接标识与路径标识必须非空，否则返回 ErrInvalidRequest；重复打开同一路径返回 ErrPathExists，操作不存在的路径返回 ErrPathNotFound。
2. 新建路径默认未启用；只有本端与对端都声明支持时才启用，任一侧撤回立即回到未启用。
3. 未启用的路径不接受发送标记，MarkSent 返回 ErrNotNegotiated，并且不改变任何计数；路径重新启用后从当时的基准继续。
4. MarkSent 要求标记数非负、字节数为正，否则返回 ErrInvalidRequest；成功后累加发送标记并增加未确认字节基准。
5. AcceptFeedback 要求反馈标记不小于该路径上次采信的反馈标记、不大于当前发送标记，覆盖字节大于零且不超过未确认字节基准；任一不符返回 ErrFeedbackInvalid 且状态不变。
6. 采信反馈后把反馈标记推进到新值，并把未确认字节基准扣减覆盖字节；覆盖字节只扣减一次。
7. 反馈必须携带路径当前代际，代际不符返回 ErrStaleGeneration，不改变计数。
8. ResetPath 使代际加一并让计数从新基准开始，路径保持原有启用状态；旧代际反馈此后不再采信。
9. 接收侧反馈缺失时，发送标记保持待核验状态，不得按零标记计入已采信反馈，也不得把未确认字节基准清零。
10. 每条连接的路径数受 MaxPathsPerConnection 限制，越界返回 ErrPathBudget；同一连接下不同路径的计数各自独立，不得互相串用。
11. Stats 返回路径数、启用路径数、采信反馈次数与拒绝反馈次数；被拒绝的反馈不得改变发送标记、反馈标记或未确认字节基准。
12. 快照必须保留各路径双侧声明、启用状态、各类计数、未确认字节基准与代际；恢复后同一代际的核验结论必须与恢复前一致，旧代际反馈仍被拒绝。

硬约束：同一路径的并发标记与反馈必须原子生效，同一代际内的最终计数等于各次生效之和（并发/原子）；启用状态、计数、未确认字节基准与代际必须随快照往返，恢复后核验结论不变（快照/恢复）；每条连接的路径数受上限约束，达到上限必须失败关闭（上限/预算）。

请交回：单侧声明时发送标记的计入结论、反馈标记回退与超出未确认字节时的处置结果，以及路径重置前后代际变化和旧反馈的核验结论。

## 运行方式

```bash
go test ./...
```
