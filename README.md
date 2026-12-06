# batch63-go-game-dev-11

模块路径：`gsb/batch63-go-game-dev-11`
包名：`task`
实现文件：`autosave_ring_keeper.go`
用例目录：`tests/`

## 题面

自动存档在写入过程中遇到介质损坏时，当前检查点指针仍然前移，重启后读到的是半截存档；环形名额用满后最旧的受保护检查点被覆盖；恢复时又采信了副本内部自述的校验值。模块 gsb/batch63-go-game-dev-11 的文件 autosave_ring_keeper.go 以包名 task 实现核心类型 AutosaveRingKeeper：自动存档先写临时副本，按写入时计算的摘要校验，只有校验通过才把当前检查点指针切到该副本，校验失败丢弃副本并保持上一检查点，环形名额用尽时只覆盖最旧且未受保护的检查点，启动时从当前指针恢复。

公开接口：NewAutosaveRingKeeper(cfg AutosaveConfig) *AutosaveRingKeeper；Config() AutosaveConfig；Stage(frame int64, label string, payload []byte) (int, error)；Commit(stagingID int) (Checkpoint, error)；Abort(stagingID int) error；Current() (Checkpoint, bool)；List() []Checkpoint；Protect(seq int) error；Unprotect(seq int) error；Recover() (Checkpoint, error)；Snapshot() ([]byte, error)；Restore(data []byte) error；Stats() AutosaveStats。

需要落地的行为：
1. 名称空白或帧号为负的暂存请求返回 ErrInvalidRequest；载荷超过单份字节预算返回 ErrTooLarge，且不留下临时副本。
2. Stage 把载荷写入以 staging/<暂存号> 为键的临时副本，记录写入时计算的摘要与字节数，返回从 1 开始递增的暂存号。
3. Commit 重新读取临时副本并重算摘要，只有与写入时记录的摘要一致才允许成为当前检查点；成功后当前指针一次替换，检查点序号从 1 开始单调递增。
4. 校验不通过的副本被删除，当前指针与环形内容保持原样，丢弃计数增加；损坏副本不得登记进环，也不得参与后续恢复。
5. Abort 删除尚未提交的临时副本并计入丢弃计数；对不存在或已删除的暂存号返回 ErrStagingNotFound，且不改变当前指针。写入中途中断留下的临时副本不进入环，启动恢复只认当前指针。
6. 环形名额用尽时只覆盖序号最小的未受保护检查点；受保护检查点不参与覆盖；若环内检查点全部受保护，新自动存档被拒绝并返回 ErrRingFull，不覆盖任何一份。
7. Protect 与 Unprotect 只作用于环内序号，未知序号返回 ErrCheckpointNotFound；重复设置或解除视为成功，受保护计数随状态变化。
8. List 按序号升序返回环内检查点；Current 返回当前指针指向的检查点，空环时返回 false；Stats 返回名额、占用、受保护、丢弃与当前序号。
9. Recover 按当前指针读取正式副本并重新计算摘要，只以写入时记录值为准，不采信副本内部自述的校验字段；通过则返回该检查点，摘要不符或副本缺失返回 ErrDigestMismatch 且指针不动。
10. 快照保存环内检查点、当前指针、下一个序号与丢弃计数；恢复后 List、Current、Stats 与恢复前一致，下一份检查点继续使用更大的序号。
11. Restore 拒绝空载荷、无法解析或自相矛盾的快照（例如当前指针指向不存在的序号），返回 ErrBadSnapshot 且现有内容完全不变；非正名额按 1 处理，非正字节预算表示不限制。

硬约束：当前指针切换是一次替换，未通过校验的副本永不成为当前（原子性）；环形覆盖只选最旧且未受保护的检查点（顺序）；环形名额与单份存档字节数都受预算约束（上限/预算）；摘要只由写入时字节决定，恢复时重算而不读取副本自述（确定性）。

请交回摘要校验失败前后的当前指针、全部检查点受保护时的写入结论，以及环形覆盖后的序号序列；以本地可见用例全部通过为交付口径，不得改动用例、跳过断言或按固定输入写死。

## 运行方式

```bash
go test ./...
```
