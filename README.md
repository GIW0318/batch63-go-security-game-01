# batch63-go-game-dev-15

模块路径：`gsb/batch63-go-game-dev-15`
包名：`task`
实现文件：`behavior_tree_interrupt_arbiter.go`
用例目录：`tests/`

## 题面

高优先级中断进入后当前分支被从头重跑，同帧多个中断都执行导致恢复点被覆盖，中断结束后恢复点条件已经失效却仍续跑，分支被反复抢占后重入次数没有上限。模块 gsb/batch63-go-game-dev-15 的文件 behavior_tree_interrupt_arbiter.go 以包名 task 实现核心类型 BehaviorTreeInterruptArbiter：高优先级中断节点进入时挂起当前运行分支并写入恢复点，中断结束后从恢复点续跑而不是从头重跑，同帧多个中断按优先级与登记序全序裁决，重入次数超过预算的分支被强制回到根重新选择。

公开接口：NewBehaviorTreeInterruptArbiter(cfg BTConfig) *BehaviorTreeInterruptArbiter；Config() BTConfig；AddNode(nodeID, parent string, priority int, interrupt bool) error；SetBranchValid(nodeID string, valid bool) error；Start(nodeID string, frame int64) error；Tick(frame int64) error；TriggerInterrupt(nodeIDs []string, frame int64) (InterruptRecord, error)；EndInterrupt(frame int64) (ResumePoint, error)；CompleteBranch(frame int64) error；Current() (BranchState, bool)；PendingResume() (ResumePoint, bool)；Stats() BTStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 节点标识为空白返回 ErrInvalidRequest，重复标识返回 ErrNodeExists，父节点不存在返回 ErrNodeNotFound；空父节点挂到根节点，节点序号按登记顺序递增，SetBranchValid 的未知节点返回 ErrNodeNotFound。
2. Start 只接受非中断节点；未知节点返回 ErrNodeNotFound，中断节点返回 ErrNotRunnable，已有分支运行时返回 ErrBranchRunning；帧号倒退返回 ErrFrameOrder。
3. Tick 每调用一次推进一个节拍，只有运行中的分支可以推进；没有分支返回 ErrNoBranch，被中断挂起返回 ErrInterrupted，帧号倒退返回 ErrFrameOrder，挂起的分支不能完成。
4. 触发中断时，同一帧的候选先做全序裁决：优先级高者生效，同优先级按登记序小者生效，其余候选丢弃并计入丢弃数。
5. 触发前校验所有候选：未知节点返回 ErrNodeNotFound，非中断节点返回 ErrNotInterrupt；任一非法时整次触发不改变运行状态。
6. 挂起与恢复点写入在同一步完成：当前节点连同节拍数、帧号与是否中断写入恢复点，随后中断节点成为当前节点且节拍清零。
7. 单帧中断次数超过预算返回 ErrInterruptBudget；恢复点嵌套深度超过预算返回 ErrResumeDepth，两种情况都不写入恢复点。
8. EndInterrupt 从最近恢复点续跑，节拍数保持挂起时的值而不是从零开始；没有活动中断返回 ErrNoInterrupt。
9. 中断节点自身可以被更高优先级中断抢占，结束内层中断后先回到被挂起的中断节点，再结束外层中断才回到原分支。
10. 分支重入次数在被抢占时递增；超过单分支重入预算时不再写恢复点，中断结束后直接回到根重新选择，旧恢复点作废。
11. 恢复点在被挂起期间条件失效时回到根而不是续跑；重入计数只在分支成功完成时清零，分支完成后退回根节点，Current 此时返回根节点。快照保留节点表、当前节点、恢复点栈与计数，恢复后 Current、PendingResume、Stats 一致；Restore 拒绝空载荷或自相矛盾的快照，返回 ErrBadSnapshot 且状态不变。

硬约束：挂起与恢复点写入在同一步完成，中断节点进入失败时原分支继续运行（原子性）；同帧中断按优先级降序、同优先级按登记序全序裁决（顺序）；单帧中断次数、单分支重入次数与恢复点深度都受预算约束（上限/预算）；节拍与帧号单调，恢复点续跑保持原节拍（确定性/帧序）。

请交回同帧两个同级中断的裁决结果、重入预算耗尽后的根选择结论，以及恢复点续跑前后的节拍对照；以本地可见用例全部通过为交付口径，不得改动用例、跳过断言或按固定输入写死。

## 运行方式

```bash
go test ./...
```
