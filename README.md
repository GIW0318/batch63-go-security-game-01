# batch63-go-safety-auth-03

模块路径：`gsb/batch63-go-safety-auth-03`
包名：`task`
实现文件：`webauthn_related_origin_registry.go`
用例目录：`tests/`

## 题面

通行密钥凭据的跨源认证请求来自清单之外、但与清单内某个源同属一个可注册域的子域，却被当作已登记源放行；清单换版后旧版本的源仍被继续接受；清单过期后仍沿用上一次的命中结果。需要在模块 gsb/batch63-go-safety-auth-03 的文件 webauthn_related_origin_registry.go 中，实现包名 task、核心类型 WebauthnRelatedOriginRegistry 的相关源声明：发布、撤回、逐源精确比对、有效时段判定、统计、快照与恢复。

公开接口：NewWebauthnRelatedOriginRegistry(cfg RelatedOriginConfig) *WebauthnRelatedOriginRegistry；Config() RelatedOriginConfig；SetNow(now time.Time)；Publish(domain string, origins []string, expiresAt time.Time) (int, error)；Withdraw(domain string) error；Version(domain string) (int, bool)；Statement(domain string) (OriginStatement, bool)；Check(domain, origin string) error；Allows(domain, origin string) (bool, error)；Stats() RelatedOriginStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 可注册域去掉空白后必须非空且不能带协议或路径，否则返回 ErrInvalidRequest；源必须能解析出协议与主机，带路径、查询、片段或用户信息一律返回 ErrInvalidOrigin。
2. 每次发布至少给出一条源；同一清单内规范化后重复的源返回 ErrDuplicateOrigin；清单源数量超过配置的每份上限返回 ErrStatementTooLarge，且不留下任何清单。
3. 源比对必须在规范化之后逐条精确相等：协议与主机统一小写、默认端口归一；不能只按字面值比较，清单内的源与请求源仅大小写不同也不算同一源，必须先规范化再判等，除默认端口归外不得做后缀、通配或子域放宽。
4. 到期时刻必须晚于当前逻辑步，等于或早于当前步返回 ErrInvalidStatement；发布成功的第一份清单版本为 1，之后每次发布版本加一，版本只增不减。
5. 每个可注册域只保留当前版本的一份清单；同一可注册域出现两份清单时按版本高者为准，不得把两份的源集合合并。
6. Check 要求该可注册域存在清单，否则返回 ErrStatementMissing；清单到达到期时刻即整体失效，返回 ErrStatementExpired，不能沿用任何旧命中。
7. 请求源不在当前清单内时返回 ErrOriginNotListed；清单外的子域即使与清单内源同属一个可注册域也不得放行。
8. Allows 与 Check 判定一致：命中返回 true 与 nil，未命中返回 false 与具体错误。
9. Withdraw 删除该可注册域的清单并返回 nil；对不存在的清单撤回返回 ErrStatementMissing；撤回后同一域的检查都返回 ErrStatementMissing。
10. Statement 返回当前清单的域、源集合、版本、签发时刻与到期时刻；Version 对未发布的域返回 0 与 false；返回的源集合是副本，调用方修改不影响登记内容。
11. Stats 返回当前登记的域数、源总数与已过期的清单数；域数包含已过期但尚未撤回的清单。
12. 快照必须保留每份清单的域、源集合、版本、签发与到期时刻以及每份清单的源数量上限，恢复后的下一次发布必须从恢复的版本继续递增；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有登记不变。

硬约束：源比对只做规范化后的逐条精确相等，后缀、通配与子域推断一律不认（确定性/顺序）；清单版本单调推进，同一版本的内容不得二次改写（幂等/顺序）；清单源数量是硬上限，超限必须整体拒绝（上限/预算）；快照与恢复必须完整往返清单版本与有效时段（快照/恢复）。

请交回清单外同可注册域子域被拒的结论、清单到达到期时刻前后的检查结果，以及并发发布同一域后得到的版本集合。

## 运行方式

```bash
go test ./...
```
