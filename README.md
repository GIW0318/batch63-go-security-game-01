# batch63-go-game-dev-17

模块路径：`gsb/batch63-go-game-dev-17`
包名：`task`
实现文件：`snapshot_baseline_tracker.go`
用例目录：`tests/`

## 题面

接收方恢复会话后收到的是相对旧基线的增量，服务端却已经把基线推进到新版本，增量被应用在错误的基线上；重建期间到达的旧确认又把刚建立的基线顶了回去；同一接收方的同一基线上还同时挂着两条未确认增量。范围是模块 gsb/batch63-go-game-dev-17 的文件 snapshot_baseline_tracker.go，包名 task，核心类型 SnapshotBaselineTracker。

公开接口：NewSnapshotBaselineTracker(cfg BaselineConfig) *SnapshotBaselineTracker；Config() BaselineConfig；RegisterReceiver(receiverID string) error；SendFull(receiverID string, entries []Entry) (FullFrame, error)；ConfirmFull(receiverID, revisionID string) error；SendDelta(receiverID string, changes []Entry) (DeltaFrame, error)；ConfirmDelta(receiverID string, seq uint64, baseRevision string) (AckResult, error)；Status(receiverID string) (ReceiverStatus, error)；Stats() BaselineStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 未确认增量总数上限、单份增量条目上限、接收方上限非正时按 1 生效；接收方标识为空返回 ErrInvalidRequest，重复登记返回 ErrReceiverExists，超过上限返回 ErrReceiverBudget。
2. 没有已确认基线时发送增量返回 ErrNoBaseline；完整快照先返回带修订标识的帧，只有 ConfirmFull 带上同一修订标识才建立基线，标识不符返回 ErrBaselineMismatch 且基线不变。
3. 每条增量只能相对已确认基线编码，序号从 1 起单调递增；增量携带的基线标识必须等于当前基线标识。
4. 同一接收方在同一基线上只允许一条未确认增量；已有未确认增量时再次请求发送，返回原增量并把 Reused 置真，不产生新序号，也不重复占用条目预算。
5. 单份增量条目数不得超过上限，超出返回 ErrDeltaTooLarge；所有接收方的未确认增量总数达到上限时返回 ErrUnackedBudget；失败的请求不留下增量。
6. 增量条目键必须非空且同一份内不得重复，否则返回 ErrInvalidEntry，且不改变任何状态。
7. ConfirmDelta 只在序号与基线标识都匹配时才推进基线；确认成功后基线标识变为新的修订，未确认增量清空，已确认增量数与已确认条目数累加。
8. 确认携带的基线标识与待确认增量的基线不一致时，先判定基线失配：丢弃该接收方的未确认增量并进入等待完整快照状态，返回 ErrBaselineMismatch；失配判定优先于序号新旧判定。
9. 重建期间到达的旧增量与旧确认全部丢弃，不得参与新基线，也不得推进新基线。
10. 重复确认同一序号不得回退基线，也不得重复累加已确认条目数；序号大于待确认序号返回 ErrUnknownDelta 且待确认增量保持不变。
11. 状态查询返回是否有基线、当前基线标识、待确认序号与条目数、是否需要完整快照；统计返回接收方数、基线数、未确认增量数、已确认增量数、已确认条目数与重建次数。
12. 快照必须保留每个接收方的基线标识、修订计数、未确认增量与确认序号；恢复后新增量序号必须从原值继续递增，恢复前已确认的基线不得被当作未确认。

硬约束：基线只在收到确认时推进，未确认增量不改变基线（原子）；同一接收方增量序号单调递增，重复确认只承认最大已确认序号（顺序）；未确认增量总数与单份条目数都必须失败关闭（上限/预算）；失配判定与基线推进互斥，同一请求只能落到一种结果（一致性）。

请交回同一接收方连续两次增量请求的序号与复用标记、一次基线失配后的状态，以及未确认增量上限被触发时的失败计数。

## 运行方式

```bash
go test ./...
```
