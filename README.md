# batch63-go-safety-sys-11

模块路径：`gsb/batch63-go-safety-sys-11`
包名：`task`
实现文件：`tmpfs_budget_guard.go`
用例目录：`tests/`

## 题面

临时文件系统在接近上限时仍然接受新的文件创建，页预算已经耗尽但 inode 预算还有余量，删除文件后等待的写入没有按登记顺序获得额度，快照恢复后页与 inode 的记账互相矛盾。范围是 gsb/batch63-go-safety-sys-11 的 tmpfs_budget_guard.go，包名 task，核心类型 TmpfsBudgetGuard，负责实例登记、页与 inode 双预算准入、用户配额、等待序列、回收状态与快照恢复。

公开接口：NewTmpfsBudgetGuard(cfg TmpfsConfig) *TmpfsBudgetGuard；Config() TmpfsConfig；CreateInstance(id string) error；Instance(id string) (InstanceInfo, bool)；Create(instanceID, fileID, owner string, size int) (Admission, error)；Write(instanceID, fileID, owner string, size int) (Admission, error)；Remove(instanceID, fileID string) error；Wait(instanceID, fileID, owner string, size int) (int, error)；Waiter(claim int) (WaiterInfo, bool)；Stats() BudgetStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 实例标识必须非空，重复登记同一实例必须失败，实例之间必须相互隔离；页大小非正时按 4096 计，预算是非正值时表示不设上限。
2. 创建文件必须按准入策略同时检查实例页预算、实例 inode 预算、用户页配额与用户 inode 配额；任一项不足都要整体拒绝，页与 inode 两类预算都不得先占用再回退。
3. 页预算按页大小向上取整，零字节文件只占 inode 不占页；尾部不足一页的碎片计入本次分配，不单独退回归属用户，口径必须唯一。
4. 扩展现有文件只补页差，缩小请求必须失败；归属用户不一致的写入必须失败，且不得改变任何预算。
5. inode 预算耗尽但页预算充足时创建文件，返回 inode 原因，页占用必须保持原值；页预算耗尽但 inode 充足时返回页原因，inode 占用保持原值。
6. 用户页配额与用户 inode 配额分别按归属用户记账，不同用户互不占用；同一用户达到页配额时，其 inode 余量不得被用来绕过页检查。
7. 实例用量达到高水位后必须拒绝新的分配并进入回收状态，即使硬上限仍有余量；释放到高水位以下后回到充足状态，才允许新的分配。
8. 等待登记按实例封顶，超过上限的等待请求失败；等待项按登记顺序形成等待序列，等待项状态只有 waiting 与 admitted 两种，释放的额度只能按先来先得重新分配。
9. 删除文件必须在同一临界区释放页与 inode 两类预算，再按等待序列依次尝试准入；头部等待项不满足时后续等待项不得越过，也不得插队。
10. 删除与写入并发时，预算释放的可见时点必须有唯一口径；写入看到的额度只能是删除完成前或完成后的一个一致快照，不允许看到一半。
11. 快照必须让页占用、inode 占用、用户配额与等待序列互相一致；恢复后继续从剩余额度裁决，不得把已用额度清零，也不得复活已经准入的等待项。
12. 统计返回实例数、文件数、页占用、inode 占用、等待项数、准入数与拒绝数；实例状态只能是 sufficient 或 reclaiming 两种。拒绝原因只能是 inode、pages、user-pages、user-inodes、reclaim 之一，成功时为空；准入结果的页与 inode 字段是本次新占用，拒绝时为零。

硬约束：页与 inode 两类预算必须在同一步检查并占用，部分成功不允许（并发/原子）；等待序列严格先来先得，删除后的再分配不得越过头部（顺序）；实例页上限、inode 上限、每用户配额与等待项数封顶（上限/预算）；两类占用、用户配额、等待序列与准入计数必须随快照往返（快照/恢复）。页预算按块取整造成的碎片损耗归属、删除与写入并发时释放的可见时点、回收后等待者的重新分配顺序都必须只有一种解释。

请交回 inode 预算耗尽而页预算充足时的拒绝原因与页占用、删除文件后等待项的准入结果，以及快照恢复后的页与 inode 占用值。

## 运行方式

```bash
go test ./...
```
