# batch63-go-safety-net-11

模块路径：`gsb/batch63-go-safety-net-11`
包名：`task`
实现文件：`mptcp_address_notice_guard.go`
用例目录：`tests/`

## 题面

一条多路径连接在新增地址后，两个子流被发到了同一地址标识下的不同地址，接收端仍然放行，回程流量被送到错误网卡；随后地址被移除，旧通告却还能让子流重新建立。范围是 gsb/batch63-go-safety-net-11 的 mptcp_address_notice_guard.go，包名 task，核心类型 MptcpAddressNoticeGuard，负责连接令牌、地址通告签名校验、地址标识独占与子流准入，冲突记录用于审计。

公开接口：NewMptcpAddressNoticeGuard(cfg GuardConfig) *MptcpAddressNoticeGuard；Config() GuardConfig；SetNow(now time.Time)；OpenConnection(connID, token string) error；RotateToken(connID, newToken string) (int, error)；Announce(connID string, req NoticeRequest, authCode string) (NoticeState, error)；OpenSubflow(connID, subflowID, addressID string) (SubflowInfo, error)；RemoveAddress(connID, addressID, token string) error；CloseSubflow(connID, subflowID string) error；CloseConnection(connID string) error；LookupNotice(connID, addressID string) (AddressNotice, bool)；Conflicts(connID string) []ConflictRecord；Stats() GuardStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 连接标识与令牌都必须非空，重复登记返回 ErrConnectionExists，未知连接返回 ErrConnectionNotFound；关闭后的连接再收到通告、子流或移除请求都返回 ErrConnectionClosed，重复关闭视为成功。
2. 令牌代际从 1 开始，RotateToken 返回新代际；新令牌为空返回 ErrInvalidRequest；轮换前已经通过校验的通告继续有效，轮换后的校验只使用当前令牌，持旧令牌签发的通告不得生效。
3. 通告请求必须带非空地址标识、非空地址、1 至 65535 的端口与不小于 1 的代际，否则返回 ErrInvalidRequest。
4. 签名校验由 NoticeSigner 完成，鉴别材料必须同时带上连接标识、地址标识、地址、端口、当前令牌与代际；校验失败返回 ErrAuthFailed，不创建通告也不占用地址标识。
5. 同一地址标识只允许一个有效地址：先通过校验的通告生效，之后同一标识携带不同地址或不同端口的通告返回 ErrAddressConflict，冲突写入该连接的冲突记录并受记录数上限约束，首个通告保持不变。
6. 同一地址标识的同一端点重复通告按代际单调处理：代际等于当前代际视为幂等成功且不刷新过期时刻，代际更小返回 ErrStaleGeneration，代际更大才替换并刷新过期时刻。
7. 每个地址标识最多一条有效通告与一个活动子流；没有有效通告或通告已过期时 OpenSubflow 返回 ErrNoticeNotFound 或 ErrNoticeExpired；子流标识重复时返回既有子流，同一地址标识再开第二个子流返回 ErrSubflowExists。
8. 通告过期由 SetNow 推进的时钟判定，过期后立即失去地址标识占用与子流准入，过期记录不进入冲突记录；过期后同一标识可以按代际 1 重新通告。
9. RemoveAddress 只接受当前令牌，令牌不符返回 ErrNotOwner；地址上仍有活动子流时返回 ErrSubflowActive；移除成功后该标识可再次被通告，重复移除返回 ErrNoticeNotFound；地址移除与子流关闭同时发生时，以先进入临界区的操作为准，通告保留结论必须与该顺序一致。
10. CloseSubflow 只关闭子流，不删除通告，也不释放地址标识；未知子流返回 ErrSubflowNotFound；关闭连接会清空该连接的通告、子流与冲突记录，但连接总数仍计入统计。
11. 每连接的有效通告数、活动子流数与冲突记录数分别受上限约束，非正上限表示不限制；达到上限时返回 ErrNoticeLimit、ErrSubflowLimit，冲突记录超出上限时淘汰最旧记录，且不产生部分写入。

硬约束：通告校验、地址标识占用与子流准入必须在同一临界区完成，并发通告同一标识只能有一个成功（并发/原子）；通告代际只能单调递增，旧代际不得覆盖新代际（顺序）；上限计数不因失败请求漂移（上限/预算）。快照必须保留连接令牌代际、全部有效通告、子流与冲突记录，恢复后过期时刻与代际必须从原值继续。

请交回同一地址标识两次通告后的有效地址、令牌轮换前后的代际，以及移除地址时活动子流的失败结论。

## 运行方式

```bash
go test ./...
```
