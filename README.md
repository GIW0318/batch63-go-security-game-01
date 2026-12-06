# batch63-go-safety-sys-01

模块路径：`gsb/batch63-go-safety-sys-01`
包名：`task`
实现文件：`pidns_init_lifetime_guard.go`
用例目录：`tests/`

## 题面

容器运行时换到新版本后，一个 PID 命名空间的初始进程已经退出，新的进程仍能带着旧代际引用加入；成员全部退出后命名空间记录没有释放，孤儿进程还在向已经终止的命名空间写入。范围是 gsb/batch63-go-safety-sys-01 的 pidns_init_lifetime_guard.go，包名 task，核心类型 PidnsInitLifetimeGuard，负责命名空间代际、初始进程存活、成员集合与孤儿归属，作为进程隔离与命名空间防护的一部分。

公开接口：NewPidnsInitLifetimeGuard(cfg PidnsConfig) *PidnsInitLifetimeGuard；Config() PidnsConfig；CreateNamespace(namespaceID string, initPID int) (NamespaceRef, error)；IssueJoinRef(namespaceID string) (NamespaceRef, error)；AdvanceGeneration(namespaceID string) (int, error)；JoinNamespace(ref NamespaceRef, pid, parentPID int) error；ExitProcess(namespaceID string, pid int) error；ReapOrphan(namespaceID string, pid int) error；Namespace(namespaceID string) (NamespaceInfo, bool)；Member(namespaceID string, pid int) (MemberInfo, bool)；Stats() PidnsStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 命名空间标识非空、初始进程标识为正，重复创建返回 ErrNamespaceExists，命名空间总数受上限约束，超限返回 ErrNamespaceLimit。
2. 创建成功后代际从 1 开始，初始进程以活动成员身份进入成员集合，返回的引用携带该代际；初始进程是唯一成员且退出时，命名空间先终止再立即释放，释放后的记录仍可查询，成员数为零且状态为已释放。
3. 加入请求必须携带与当前代际一致的引用；代际不符返回 ErrStaleGeneration，命名空间已终止或已释放返回 ErrNamespaceTerminated，且成员集合保持不变。
4. 成员标识必须为正且在同一命名空间内唯一，重复加入返回 ErrMemberExists；父进程标识非零但不在成员集合时返回 ErrMemberNotFound，为零时归到初始进程名下。
5. 每命名空间成员数受上限约束，超限返回 ErrMemberLimit；每命名空间可发放的代际引用数同样封顶，超限返回 ErrRefLimit，创建返回的引用计入引用数且引用不因一次加入而消耗。
6. AdvanceGeneration 只对活动命名空间可用，代际单调加一并把已发放引用全部作废、引用计数归零；终止或已释放的命名空间调用返回 ErrNamespaceTerminated。
7. 初始进程退出会把命名空间置为终止，其余活动成员全部转为孤儿并继续占用成员名额；此后不再允许加入或派生，命名空间在最后一个成员被回收时释放。
8. 非初始成员正常退出时立即回收，其名下的活动子成员按孤儿归属规则转交给初始进程；如果命名空间已经终止，子成员保持孤儿状态。
9. ReapOrphan 只回收孤儿状态成员，活动成员返回 ErrNotOrphan，已回收成员返回 ErrMemberReclaimed；回收最后一个孤儿后终止的命名空间转为已释放。
10. 初始进程退出与最后一个成员退出同时发生时，以一次临界区提交的结果为准，命名空间状态只能是终止或释放中的一种，不得出现成员为零但仍为活动的记录。
11. 孤儿在命名空间终止后仍保留成员身份与原有父进程归属，直到被回收或快照恢复；代际回绕后旧引用的识别必须依赖引用中的代际值，不得按编号大小推断。
12. 快照必须保留命名空间代际、成员状态、孤儿父进程归属与已发放引用计数；恢复后不得重复发放旧代际引用，恢复后的孤儿仍按终止命名空间的规则回收。

硬约束：初始进程退出、终止标记与新成员拒绝必须在同一临界区生效（并发/原子）；命名空间代际、成员集合、孤儿归属与引用计数随快照保留（快照/恢复）；成员数、命名空间数与代际引用数封顶，失败加入不得占用名额（上限/预算）。

请交回初始进程退出后的成员状态、最后一个孤儿被回收时的命名空间状态，以及代际推进前后引用的加入结论。

## 运行方式

```bash
go test ./...
```
