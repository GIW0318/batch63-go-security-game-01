# batch63-go-safety-sys-07

模块路径：`gsb/batch63-go-safety-sys-07`
包名：`task`
实现文件：`ioprio_baseline_guard.go`
用例目录：`tests/`

## 题面

一批批处理任务在同一台机器上争用磁盘带宽时，管理员发现两类异常：普通进程把自己的 I/O 优先级改到实时类后仍被长期保留；控制组调整后，原本被提权的进程没有回到新组的基线，继续以旧的高优先级写入。范围是 gsb/batch63-go-safety-sys-07 的 ioprio_baseline_guard.go，包名 task，核心类型 IoprioBaselineGuard，负责控制组基线登记、进程创建与派生、优先级下调与提权裁决、控制组迁移后的基线重算，以及快照与恢复。

公开接口：NewIoprioBaselineGuard(cfg IoprioConfig) *IoprioBaselineGuard；Config() IoprioConfig；CreateGroup(groupID string, baseline IOPriority) error；Group(groupID string) (GroupState, bool)；Spawn(pid int, groupID string) (ProcessState, error)；SetPriority(pid int, prio IOPriority, privileged bool) error；Migrate(pid int, groupID string) (IOPriority, error)；Fork(parentPID, childPID int) (ProcessState, error)；Exec(pid int) (IOPriority, error)；Process(pid int) (ProcessState, bool)；Stats() GuardStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 控制组标识必须非空，基线策略类别只能取空闲、尽力、实时三类，级别限定在 0 到 7；重复登记同一控制组必须失败。
2. 进程创建时当前优先级等于所属控制组基线，基线代号从 1 开始；进程号非正或重复创建都不得留下半成品状态。
3. 下调优先级不需要特权：同类中更大的级别或更低的类别都算下调，重复设置同一优先级不消耗任何预算。
4. 任何上调都需要特权；没有相应权限的上调请求必须被拒绝，并保持当前优先级与控制组记账不变。
5. 上调到基线之上时按控制组消耗提权预算，预算以当前处于基线之上的进程数计；超出预算的请求失败关闭，不得先改状态再回滚。
6. 实时类进程数按控制组封顶；进入实时类前先检查该上限，再检查提权预算，任一项不足都不得改变优先级、实时类计数或预算计数。
7. 控制组迁移只在目标组存在时进行；迁移后基线取目标组基线，当前优先级取原当前值与新基线中较低者，基线代号加一。
8. 迁移必须在同一临界区内释放原控制组的实时类与提权记账，再在新组重新记账；迁移到同一组视为成功且不改变代号。
9. 派生继承父进程的当前优先级与基线；父进程处于基线之上时，子进程也占用提权预算，预算不足时子进程从基线开始而不是继承高优先级。
10. 执行新程序后当前优先级回到所属组基线，释放提权与实时类记账，并把基线代号加一。
11. 同一进程被多个线程分别设置时，以合并后的进程级优先级进入裁决，模块不保存线程分片；迁移与提权请求交错时，后续请求一律以迁移完成后的新基线为准。
12. 快照必须保留控制组基线、进程当前值与基线、基线代号以及两类记账；恢复后继续按剩余预算裁决，不得把已消耗的提权预算清零。统计返回控制组数、进程数、实时类进程数、高于基线的进程数与已用提权预算。

硬约束：优先级写入与基线比较必须在同一临界区完成，并发提权只能让预算内的请求成功（并发/原子）；迁移后的基线重算必须先于任何提权裁决（顺序）；提权预算与实时类进程数按控制组封顶，超限必须失败关闭（上限/预算）；基线代号与两类记账必须随快照往返（快照/恢复）。派生与执行同时发生时，基线继承和重算的先后顺序由临界区固定，不允许出现先继承旧基线再补算的中间态。

请交回同一控制组内提权预算耗尽时的拒绝次数、进程迁移前后的基线代号，以及迁移后当前优先级回落到的值。

## 运行方式

```bash
go test ./...
```
