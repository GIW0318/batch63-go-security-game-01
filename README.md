# batch63-go-safety-auth-15

模块路径：`gsb/batch63-go-safety-auth-15`
包名：`task`
实现文件：`grant_management_journal.go`
用例目录：`tests/`

## 题面

授权记录的管理请求在基线版本上互相踩踏：替换请求把未声明的旧明细保留下来，合并请求把重名明细直接覆盖，撤销后的授权标识又被新的请求重新写活；两个并发请求都能推进版本，导致授权明细与版本号对不上。授权范围一旦被悄悄扩大，下游按明细判断能力时就会放行本不该有的动作。

需要在模块 `gsb/batch63-go-safety-auth-15` 的文件 `grant_management_journal.go` 中实现包名 `task`、核心类型 `GrantManagementJournal` 的授权记录：创建授权与范围、按动作类型应用管理请求、推进基线版本、记录操作历史、撤销与快照。

公开接口：NewGrantManagementJournal(cfg GrantJournalConfig) *GrantManagementJournal；Config() GrantJournalConfig；CreateGrant(grantID string, scope GrantScope, details []GrantDetail) (GrantRecord, error)；Apply(req ManageRequest) (GrantRecord, error)；Revoke(grantID string, baseVersion int) (GrantRecord, error)；Lookup(grantID string) (GrantRecord, bool)；History(grantID string) []ManageRecord；Stats() GrantJournalStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 创建授权时授权标识、资源前缀与动作集合必须非空，动作集合不得重复；明细标识、资源与动作都必须非空，同一请求内的明细标识不得重复；违反任一项返回 ErrInvalidRequest，重复授权标识返回 ErrGrantExists。
2. 范围由创建时的资源前缀与动作集合固定，之后任何请求都不得扩大范围；明细资源必须等于前缀或以“前缀加斜杠”开头，按段边界比较，动作必须落在动作集合内，越界返回 ErrScopeViolation。
3. 明细数量受 MaxDetails 限制，非正值表示不限制；创建或写入后超过上限返回 ErrDetailBudget，整单拒绝。
4. Apply 只接受 merge 与 replace 两种动作，其他动作返回 ErrInvalidRequest；授权不存在返回 ErrGrantNotFound，已撤销返回 ErrGrantRevoked，基线版本与当前版本不一致返回 ErrVersionConflict。
5. 合并只追加标识未出现过的明细，原有明细保持不变；请求中出现已存在的明细标识返回 ErrDetailExists，不得覆盖，也不得部分追加。
6. 替换按请求整体重建明细集合，请求中省略的明细视为删除；请求内部的明细标识重复返回 ErrInvalidRequest。
7. 每个被接受的管理请求只把版本推进一格，被拒绝的请求不得推进版本；同一授权标识上的并发管理请求只能有一个推进版本。
8. 撤销必须携带当前基线版本，成功后把记录标记为已撤销并推进版本；重复撤销返回 ErrGrantRevoked，未知授权返回 ErrGrantNotFound。
9. 撤销后的授权标识不得被任何后续管理请求重新写活，后续请求一律失败，不能靠替换或合并恢复已撤销记录。
10. 历史按发生顺序记录每一次尝试，包括被拒绝的尝试，包含动作、基线版本、结束版本、是否接受与请求中的明细标识，被拒绝的尝试结束版本取当时的当前版本；Lookup 返回记录副本，Stats 返回授权数、已撤销数、接受数、拒绝数以及合并与替换的接受次数。
11. 快照必须保留明细、版本、撤销标记、历史与统计计数；恢复后版本从原值继续推进，已撤销记录保持撤销，历史顺序不变；Restore 收到空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：同一授权标识上的并发管理请求只能有一个推进版本，其余必须返回 ErrVersionConflict（并发/原子）；明细、版本、撤销标记与历史必须随快照往返，恢复后不得复活已撤销授权（快照/恢复）；每次接受的请求只推进一格版本，被拒绝的请求零推进（幂等/顺序）；明细集合不得出现部分写入，任何失败都保持原有明细与版本（原子）。

请交回替换与合并对同一授权的作用差异、基线版本冲突与重名明细两种拒绝下的版本与明细状态、撤销前后的版本变化，以及快照恢复前后的历史条数与版本比对。

## 运行方式

```bash
go test ./...
```
