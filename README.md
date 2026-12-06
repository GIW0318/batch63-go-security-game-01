# batch63-go-safety-sys-08

模块路径：`gsb/batch63-go-safety-sys-08`
包名：`task`
实现文件：`utmp_append_guard.go`
用例目录：`tests/`

## 题面

同一台机器在两次启动之间多次出现登录认证记录错乱：同一终端同时存在两条活动记录，新的登录没有把旧的结束记录写下去；修复标记插入后序号出现重复；跨启动读取时旧启动的记录被当成当前活动。范围是 gsb/batch63-go-safety-sys-08 的 utmp_append_guard.go，包名 task，核心类型 UtmpAppendGuard，负责启动登记、登录记录追加、同终端活动会话的唯一性、修复标记与按启动过滤的读取。

公开接口：NewUtmpAppendGuard(cfg UtmpConfig) *UtmpAppendGuard；Config() UtmpConfig；BeginBoot(bootID string, bootTime time.Time) error；Boot(bootID string) (BootState, bool)；StartSession(bootID, terminal, user, host string, at time.Time) (LoginRecord, error)；EndSession(bootID, terminal string, at time.Time) (LoginRecord, error)；Repair(bootID string, at time.Time) (LoginRecord, error)；Record(bootID string, seq uint64) (LoginRecord, bool)；ActiveSession(bootID, terminal string) (SessionState, bool)；Records(bootID string) []LoginRecord；Stats() UtmpStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 启动标识必须非空，启动时刻不得为零值；重复登记同一启动标识必须失败，未知启动标识上的任何追加都返回启动不存在。
2. 终端与用户字段必填，终端、用户、主机三个字段长度都受配置上限约束；超长请求必须拒绝，且不得推进序号或改变活动会话。
3. 记录时间不得早于启动时刻；结束时间不得早于同终端活动会话的开始时刻；违反时间边界的请求不得留下记录。
4. 每个启动标识的序号从 1 开始单调递增，追加不得覆盖既有记录；记录读取只返回指定启动标识的链，跨启动记录不参与活动会话判定。
5. 同一终端已有活动记录时，开始新会话必须在同一临界区先追加旧记录的结束记录，再追加新的开始记录；两次追加之间不允许插入其他记录。
6. 同一终端与同一用户同时只允许一条活动记录；不同终端各自独立，结束一条终端不得影响其他终端的活动会话。
7. 结束记录必须沿用原活动会话的用户归属，并标记为非活动；写入后该终端不再有活动会话，重复结束必须失败且不追加记录。
8. 没有活动会话时结束请求失败，不得写入结束记录；未知终端上的结束请求同样不得改变序号。
9. 修复标记只能追加，数量按启动标识受配置封顶；超过上限的修复请求失败且不改变序号；修复标记本身不得改写任何历史记录。
10. 启动标识缺失的旧记录不参与任何活动会话判定，但仍保留在历史链中，不得被删除或覆盖。
11. 同一终端并发开始多个会话时，最终只能留下一个活动会话；哪个请求成为最终活动记录由临界区顺序决定，模块不额外保存用户分片。
12. 快照必须保留每个启动的启动时刻、完整记录链、活动会话与修复计数；恢复后新记录从原序号继续，活动会话必须能重新判定。统计返回启动数、记录数、活动会话数与修复标记数。

硬约束：旧记录结束与新记录开始必须在同一临界区完成，并发开始后只能有一个活动会话（并发/原子）；序号单调递增且不得覆盖历史，修复标记只能追加（顺序）；单记录字段长度、每终端活动记录数与修复标记数封顶（上限/预算）；启动时刻、记录链、活动会话与修复计数必须随快照往返（快照/恢复）。修复标记插入后序号连续性的判定口径必须固定，不能一半按物理位置、一半按逻辑序号。

请交回同一终端连续开始两次会话后两条记录的类型与序号、时间早于启动时刻时的拒绝结果，以及快照恢复后下一条记录的序号。

## 运行方式

```bash
go test ./...
```
