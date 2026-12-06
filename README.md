# batch63-go-safety-auth-12

模块路径：`gsb/batch63-go-safety-auth-12`
包名：`task`
实现文件：`credential_origin_matcher.go`
用例目录：`tests/`

## 题面

凭据管理器在自动填充时把条目铺到了不该出现的源上：仅子域不同的页面拿到了同一条目，路径前缀只差一个字符的页面也被视为命中；关联应用只登记站点一侧声明也能触发填充，来源换成另一个协议仍被当成同一个源。填充错误会把凭据送到错误的来源，必须先按可注册域收紧候选，再按精确源与路径段确认。

需要在模块 `gsb/batch63-go-safety-auth-12` 的文件 `credential_origin_matcher.go` 中实现包名 `task`、核心类型 `CredentialOriginMatcher` 的源匹配：登记凭据条目、规范化来源、编译精确源与可注册域两层索引、处理关联应用的双向声明、给出候选与填充决定，并支持快照。

公开接口：NewCredentialOriginMatcher(cfg MatcherConfig) *CredentialOriginMatcher；Config() MatcherConfig；NormalizeOrigin(origin Origin) (Origin, error)；RegisterEntry(entry CredentialEntry) error；RemoveEntry(entryID string) error；BindEntryApp(entryID, appID string) error；DeclareAppOrigin(appID string, origin Origin) error；Match(request Origin, appID string) (MatchDecision, error)；Stats() MatcherStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 来源规范化：协议只接受 http 与 https，方案与主机统一小写，主机末尾的点去掉；端口为 0 时按协议取默认端口，其余端口必须在 1 到 65535 之间；路径为空时记为根路径，必须以单个斜杠开头并去掉末尾斜杠；任一不满足返回 ErrInvalidRequest。
2. 登记条目时条目标识与用户名必须非空，来源先规范化；重复条目标识返回 ErrEntryExists，未知条目的关联声明返回 ErrEntryNotFound。
3. 条目按主机末两级域名归入可注册域：请求与条目的可注册域不同即不得填充，不能因域名相似或一方为另一方子域而放行；仅子域不同也不构成同一来源。
4. 精确来源要求协议、主机、端口完全一致；http 与 https 即使主机和路径相同也不得互相视为同一来源。
5. 路径前缀按段比较：条目路径为 /app 时匹配 /app 与 /app/x，不匹配 /apple；条目没有路径时只匹配站点根，不得扩散到任意路径。
6. 主机按字符规范化后比较；规范化后仍不同的同形异义域名一律拒绝，不得按视觉相似放行。
7. 候选包含条目标识、用户名与是否关联应用；顺序固定为路径更具体的在前，同一路径按条目标识升序，同一请求在同一状态下重复匹配得到相同顺序。
8. 候选数量受 MaxCandidates 限制，非正数表示不限制；被截断时返回不超过上限的候选并把截断标记置位，选中项取候选中的第一项。
9. 关联应用必须双向登记：请求未带应用标识时，带关联应用的条目都不得填充；请求带应用标识时，站点侧声明、应用侧来源声明与条目来源必须一致，只有一侧声明不得填充。
10. 移除条目同时去掉它的站点侧声明，未知条目返回 ErrEntryNotFound；重复移除返回同一错误；Stats 返回条目数、两侧声明数与命中、未命中数。
11. 快照必须保留条目、两侧声明与命中、未命中计数；恢复后同一请求得到同一候选顺序与选中项，配置沿用快照值；Restore 收到空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：同一 EntryID 的并发登记只能有一个成功，其余必须返回 ErrEntryExists（并发/原子）；条目、两侧声明与计数必须随快照往返，恢复后不得丢失任一方向的应用声明（快照/恢复）；候选上限是硬预算，返回数量不得超过上限（上限/预算）；候选顺序与选中项只由条目、来源与声明决定，不受登记顺序影响（确定性）。

请交回子域差异、跨可注册域与路径段差异三种请求下的填充结论，关联应用两侧声明不一致与一致时的候选差异，以及快照恢复前后的候选顺序比对。

## 运行方式

```bash
go test ./...
```
