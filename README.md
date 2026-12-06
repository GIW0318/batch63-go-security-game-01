# batch63-go-safety-sys-10

模块路径：`gsb/batch63-go-safety-sys-10`
包名：`task`
实现文件：`setid_bit_sanitizer.go`
用例目录：`tests/`

## 题面

某台机器带权限位的可执行文件在属主变更后仍然带着 setuid 位，普通用户写入后 setgid 位也没有按预期保留或清除；旧属主代际的置位请求在新属主生效后又被应用，导致模式位回退。范围是 gsb/batch63-go-safety-sys-10 的 setid_bit_sanitizer.go，包名 task，核心类型 SetidBitSanitizer，负责 inode 模式位、属主代际、属主与属组变更、写入时的清位、显式置位请求与审计字段。

公开接口：NewSetidBitSanitizer(cfg SanitizerConfig) *SetidBitSanitizer；Config() SanitizerConfig；AddInode(id, owner, group string, mode uint32, readOnly bool) error；Inode(id string) (InodeInfo, bool)；ChangeOwner(id, newOwner string, expectedGeneration int) (ModeChange, error)；ChangeGroup(id, newGroup string, expectedGeneration int) (ModeChange, error)；Write(id string, privileged bool, expectedGeneration int) (ModeChange, error)；SetReadOnly(id string, readOnly bool) error；RequestSetuid(id string, expectedGeneration int) (int, error)；RequestSetgid(id string, expectedGeneration int) (int, error)；ApplyPending(id string) (ModeChange, error)；CancelPending(id string) int；Audit(id string) []string；Stats() SanitizerStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. inode 标识、属主、属组都必须非空，模式不得超过 07777；重复标识必须失败，初始模式允许携带 setuid 与 setgid，属主代际从 0 开始。
2. 属主或属组变更前必须校验属主代际；代际不匹配返回旧代际错误，模式、属主与代际都保持不变。
3. 属主变更必须在同一临界区清零 setuid 与 setgid，并推进属主代际；属组变更同样清零并推进代际，不允许只清一位。
4. 新旧属主相同或新旧属组相同时不推进代际，也不清零模式位；属主与属组同时变更时固定先清零再推进代际，顺序只有一种。
5. 非特权写入只清除 setuid，setgid 保持不变；重复的非特权写入不得重复推进代际或重复记审计。
6. 特权写入可以保留 setuid 与 setgid，但必须在同一操作内确认属主代际未变；代际不匹配必须拒绝，不允许先写后校验。
7. 显式置位请求必须携带当前属主代际，只读挂载上的请求直接拒绝；请求本身不立即改变模式，而是进入待处理集合并记录到 inode 审计字段。
8. 每个 inode 的待处理置位数有上限；超过上限的请求失败且不得改变模式、代际或审计之外的任何状态。
9. 应用待处理请求时只应用代际仍匹配的请求；旧代际请求必须作废，不得把位设置到新的属主代际上。
10. 属主或属组变更后，此前登记的待处理请求全部失效；取消请求返回被丢弃的数量，重复取消返回零。
11. 审计字段按 inode 封顶，只保留最近的记录；挂载转为只读时，已经在内存中的待处理请求如何处置必须有唯一口径，不得部分应用。
12. 快照必须保留模式、属主、属组、属主代际、只读状态、待处理请求与审计字段；恢复后旧代际请求仍然失效。统计返回 inode 数、setuid 数、setgid 数、代际总和、待处理请求数与审计条数。

硬约束：属主变更与 setuid、setgid 清零必须在同一临界区完成，并发变更只能有一个代际成功（并发/原子）；属主代际单调递增，旧代际的置位请求一律失效（单调/顺序）；每 inode 审计字段长度与待处理置位数封顶（上限/预算）；模式、代际、待处理集合与审计字段必须随快照往返（快照/恢复）。

请交回非特权属主变更前后的模式位与代际、携带旧代际的置位请求结果，以及属主变更后待处理请求的应用结论。

## 运行方式

```bash
go test ./...
```
