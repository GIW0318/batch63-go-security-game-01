# batch63-go-game-dev-16

模块路径：`gsb/batch63-go-game-dev-16`
包名：`task`
实现文件：`lockstep_frame_gate.go`
用例目录：`tests/`

## 题面

联机对局进入第三个逻辑帧后，两名玩家的画面开始分叉：一端认为该帧已经提交，另一端仍在等第三名玩家的输入；同一帧的合成摘要还会随输入到达顺序变化，主机重连后甚至把已经跳过的帧重新算了回来。帧门只有在全部在线对端的输入摘要到齐后才推进，缺输入的对端只能按空摘要占位，占位本身不得推动帧门。范围是模块 gsb/batch63-go-game-dev-16 的文件 lockstep_frame_gate.go，包名 task，核心类型 LockstepFrameGate。

公开接口：NewLockstepFrameGate(cfg GateConfig, hostPeerID string) *LockstepFrameGate；Config() GateConfig；HostPeer() string；JoinPeer(peerID string) error；LeavePeer(peerID string) error；OnlinePeers() []string；SubmitInput(frame uint64, peerID, digest string) (SubmitReport, error)；Advance() AdvanceReport；Skip(frames int) (SkipReport, error)；CurrentFrame() uint64；FrameRecord(frame uint64) (FrameMarker, bool)；Stats() GateStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 构造时主机对端直接在线；停滞阈值、单次跳过上限、在线对端上限非正时按 1 生效；主机标识为空时后续操作返回 ErrInvalidRequest。
2. 上线对端标识必须非空且唯一，重复上线返回 ErrPeerExists，超过在线对端上限返回 ErrPeerBudget；OnlinePeers 按标识升序返回。
3. 主机不能下线，尝试下线返回 ErrHostLeave；未知对端下线返回 ErrPeerUnknown；离开的对端不再计入当前帧的必需输入。
4. 输入只能提交给当前帧，早于当前帧返回 ErrFrameClosed，晚于当前帧返回 ErrFrameAhead；对端不在线返回 ErrPeerUnknown，摘要为空返回 ErrInvalidRequest。
5. 同一对端在同一帧重复提交时只保留首个摘要并累加重复计数，重复摘要不得覆盖首个摘要，也不得让该帧提前到齐。
6. 在线对端按标识升序参与摘要合成；输入内容相同而提交顺序不同时，得到的合成摘要必须一致。
7. Advance 只在全部在线对端都提交了当前帧输入时提交该帧；缺输入时返回缺失对端列表并累加停滞计数，帧号保持不变。
8. 连续停滞计数严格超过阈值后 Skip 才被允许；未超过时调用 Skip 返回 ErrSkipNotEligible，失败调用不改变帧号也不清零停滞计数。
9. 主机自己的当前帧输入缺失时不得发起跳过，Skip 返回 ErrHostInputPending，帧号与停滞计数都保持不变。
10. Skip 按请求帧数执行，但单次最多跳过配置上限；每个被跳过的帧写入跳过标记并立即前移帧号，跳过后停滞计数归零。
11. 被跳过的帧不补算、不重放；对端恢复后只向新的当前帧提交输入，旧帧的迟到输入不得改变当前帧门。
12. 已提交与已跳过的帧标记只增不改，帧号只允许单调递增；快照必须带上当前帧、在线对端、当前帧输入、停滞计数、累计计数与全部标记，恢复后从原帧继续。

硬约束：帧门提交与输入写入必须同时生效，任一帧未到齐不得部分推进（原子）；输入按对端标识规范排序后再合成，帧号单调递增（顺序）；停滞阈值、单次跳过上限与在线对端上限都必须失败关闭（上限/预算）；同一输入集合在任何提交顺序下摘要相同（确定性）。

请交回一次跨帧推进的摘要一致性结论、一次跳过前后的帧标记，以及在线对端上限被触发时的失败计数。

## 运行方式

```bash
go test ./...
```
