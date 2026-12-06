# batch63-go-game-dev-12

模块路径：`gsb/batch63-go-game-dev-12`
包名：`task`
实现文件：`replay_keyframe_indexer.go`
用例目录：`tests/`

## 题面

对局录像回放到任意帧时，播放器从上一段段首重演却只推进了预算帧就停下；索引缺失的段直接从头重演，导致状态与顺序播放不一致；封段与关键帧不是同一时刻完成，未封尾段被提前写进索引。模块 gsb/batch63-go-game-dev-12 的文件 replay_keyframe_indexer.go 以包名 task 实现核心类型 ReplayKeyframeIndexer：录像按固定帧数分段并只在段首写关键帧，定位任意帧时先跳到不晚于目标的最近关键帧，再按段内确定性输入重演到目标帧，索引缺失的段回退到上一段首，重演不改变录像内容。

公开接口：NewReplayKeyframeIndexer(cfg ReplayConfig, initial FrameState) *ReplayKeyframeIndexer；Config() ReplayConfig；Record(frame int64, move int, fire bool) (FrameState, error)；SealSegment() (SegmentInfo, error)；BuildIndex() (int, error)；Locate(frame int64) (LocateResult, error)；Position() int64；Segments() []SegmentInfo；Segment(seq int) (SegmentInfo, bool)；Snapshot() ([]byte, error)；Restore(data []byte) error；Stats() ReplayStats。

需要落地的行为：
1. 录像帧号从 1 开始且必须连续，Record 只接受上一帧加一，否则返回 ErrFrameOrder；输入按帧号升序应用，移动量累加，开火在弹药大于零时扣一，弹药不会为负。
2. 第一段从帧 1 开始，段首关键帧是帧 0 的初始状态，KeyframeFrame 等于 StartFrame 减一；段内帧数达到固定段长时自动封段并记录该段结尾帧号。
3. SealSegment 可以提前封住未满段，封段与关键帧在同一步完成；没有开段时返回 ErrNoOpenSegment。
4. 未封段的尾段不进入索引；BuildIndex 只为已封且未建索引的段增加条目，返回新增条目数，已建段不重复计数。
5. 索引条目上限：本次会增加超过上限时整批不加，返回 ErrIndexFull，已有索引保持原样；再次调用 BuildIndex 返回 0。
6. Locate 只接受 1 到已录末帧之间的目标，超出已录范围返回 ErrFrameOutOfRange；定位时跳到不晚于目标帧的最近已建索引段首，重演帧数等于目标帧减去关键帧帧号。
7. 目标落在索引缺失的段或未封尾段时，只允许回退到上一段首重演，不得从头重演整段录像。
8. 重演按帧号升序使用已录输入，得到的状态必须与顺序播放到同一帧的状态逐项一致，重演只读录像，不改变任何已录内容。
9. 重演帧预算不足时定位失败并返回 ErrReplayBudget，播放位置保持原值；只有成功定位才把位置更新为目标帧。
10. 快照保留已录输入、段表、已建索引标记、最后帧与播放位置；恢复后 Segments、Stats、Position 与恢复前一致，定位行为不变。
11. Restore 拒绝空载荷、无法解析或段表自相矛盾的快照（例如段序号或帧区间不连续），返回 ErrBadSnapshot 且现有录像不变；非正段长按 1 处理，非正预算表示不限制。

硬约束：封段与关键帧在同一段结束时一步完成，未封段不进入索引（原子性）；定位只允许跳到不晚于目标帧的关键帧，重演按帧号升序（顺序）；单段帧数、重演帧数与索引条目都受预算约束（上限/预算）；定位只读取录像，不修改已录内容（确定性）。

请交回段中间帧的定位起点与重演帧数、索引缺失时的回退段首，以及预算不足时的位置保持结论；以本地可见用例全部通过为交付口径，不得改动用例或按固定输入写死。

## 运行方式

```bash
go test ./...
```
