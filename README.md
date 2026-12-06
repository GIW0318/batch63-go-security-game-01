# batch63-go-safety-sys-06

模块路径：`gsb/batch63-go-safety-sys-06`
包名：`task`
实现文件：`dmesg_cursor_guard.go`
用例目录：`tests/`

## 题面

内核日志缓冲回绕后，运维按上次游标继续读取，拿到的却是从缓冲中间开始的记录，中间一段被静默跳过；另一台机器上未授权的读取者直接看到了原始日志内容。读取授权被收回后，同一个读取者仍能按旧游标读到原始记录；机器重启后游标跨了启动代际，读取端没有收到任何需要重新对齐的信号。需要在模块 gsb/batch63-go-safety-sys-06 的文件 dmesg_cursor_guard.go 中实现包名 task、核心类型 DmesgCursorGuard 的日志游标守卫，负责启动代际、环形缓冲、读取者权限、摘要与原始视图隔离、独立游标与重新同步。

公开接口：NewDmesgCursorGuard(cfg DmesgConfig) *DmesgCursorGuard；Config() DmesgConfig；StartBoot(generation int) error；Append(severity int, message string) (DmesgRecord, error)；RegisterReader(readerID string) error；Grant(readerID string) error；Revoke(readerID string) error；Read(readerID string, max int) (DmesgReadView, error)；Resync(readerID string) error；Cursor(readerID string) (DmesgCursor, bool)；Stats() DmesgStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

故障与边界：
1. 启动代际必须为正且严格递增，首次启动后环形缓冲清空、序号重新计数；代际不增或为零返回 ErrInvalidRequest。
2. 写入日志要求已经启动，严重度必须在允许范围内，消息长度不得超过上限，否则返回 ErrInvalidRequest；每条记录带当前代际与递增序号。
3. 缓冲写满后覆盖最旧记录；被覆盖序号的游标视为失效，读取返回需要重新同步的结果，且不得跳过仍然保留的最旧记录。
4. 注册读取者要求标识非空且不重复，读取者数达到上限返回 ErrReaderLimit；新读取者游标从当前保留的最旧序号开始。
5. 未授权读取者只能拿到摘要视图：记录保留代际、序号与严重度，消息被替换为脱敏摘要；读取后游标推进到已返回记录的下一序号。
6. 授权后按同一游标读取原始记录；撤销授权立即生效，撤销后的下一次读取只返回摘要视图，已经读出的记录不回溯脱敏。
7. 游标只能前进，读取返回的序号必须严格大于游标原值；单次读取条数非正或超过上限返回 ErrInvalidRequest，到达末尾时返回空结果且游标不变。
8. 游标代际与当前代际不一致时不能直接读取，必须重新同步；重新同步把游标对齐到当前代际与最旧保留序号，已对齐的游标再次同步返回 ErrCursorValid。
9. 读取视图需要标明是否脱敏、是否要求重新同步、代际与读取者，调用方据此决定展示摘要还是原始内容；游标查询返回当前游标与授权状态。
10. 快照保留启动代际、缓冲记录、序号、读取者授权与游标；恢复后读取从原游标继续，跨代际或回绕失效状态不得丢失，空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。
11. 授权切换、撤销与读取在同一临界区完成，同一读取者的并发读取不得重复返回同一序号；统计返回缓冲条数、读取者数、写入总数、读取次数与重新同步次数。

硬约束：授权状态与游标可见范围在同一临界区切换（并发/原子）；游标单调前进，不得跨启动代际回退（顺序）；读取者数、单次读取条数与单条记录长度同时封顶（上限/预算）。

请交回未授权读取与授权读取同一游标区间的视图差异、回绕失效后重新同步的首条序号，以及快照恢复后游标的代际与下一序号。

## 运行方式

```bash
go test ./...
```
