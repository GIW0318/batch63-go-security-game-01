# batch63-go-game-other-02

模块路径：`gsb/batch63-go-game-other-02`
包名：`task`
实现文件：`friend_graph_arbiter.go`
用例目录：`tests/`

## 题面

好友关系出现互不一致：一方界面显示已是好友，另一方仍是待确认；同一对玩家在同帧互相发起请求后留下两条待确认记录；拉黑之后对方仍能继续发来请求；好友数量超过上限时新确认被拆掉了一半关系。请求、关系与拉黑名单分别写入，失败时只回退其中一侧。需要修复模块 gsb/batch63-go-game-other-02 中文件 friend_graph_arbiter.go、包名 task、核心类型 FriendGraphArbiter 的双向好友确认、拉黑覆盖与同帧互发合并。

公开接口：NewFriendGraphArbiter(cfg FriendConfig) *FriendGraphArbiter；Config() FriendConfig；Request(reqID, from, to string, frame int) error；Accept(reqID string, frame int) error；Reject(reqID string, frame int) error；Block(from, to string, frame int) error；Unblock(from, to string) error；IsFriend(left, right string) bool；Status(left, right string) string；PendingOf(player string) []FriendRequest；FriendsOf(player string) []string；BlockedOf(player string) []string；Stats() FriendStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 请求号、发起方与接收方都必须非空，发起方与接收方不能相同，帧号不能为负；违反返回 ErrInvalidRequest，自我请求返回 ErrSelfRequest；同一请求号重复提交同一内容视为成功。
2. 同一对玩家同一方向只保留一条待确认请求；再次发起返回 ErrRequestExists，不新增待确认，也不改变原请求的帧号。
3. 单方请求只登记为待确认，不产生好友资格；状态查询对待确认对端返回 pending，双方查询一致。
4. 双方在同一帧互相发起请求时直接合并为已确认好友，不残留两条待确认；确认记录使用两个请求号中较小者，好友关系同时写在两侧。
5. Accept 要求请求号对应待确认记录，否则返回 ErrRequestNotFound；确认时同时写入双方关系并清除该对玩家的待确认，任一侧写入失败则两侧都不变。
6. 好友数达到 MaxFriends 时新的确认返回 ErrFriendLimit，已有好友关系保持完整；拒绝只清待确认，不触碰已有关系。
7. Reject 清除对应待确认记录，并从当前帧开始对这对玩家设置拒绝冷却；冷却期内任一方再次发起返回 ErrRejectCooldown。
8. 拒绝冷却按配置帧数推进，当前帧达到拒绝帧加冷却帧数后可重新发起；冷却不作用于其它对端。
9. 拉黑优先于任何待确认请求：拉黑时解除该对玩家的好友关系、清空两个方向的待确认，并让此后任一方向的请求返回 ErrBlocked。
10. 拉黑名单条数受 MaxBlocked 限制，达到上限返回 ErrBlockedLimit；重复拉黑同一对端视为成功，不重复计数，也不扩大名单。
11. 解除拉黑移除屏蔽并回到无关系状态，未拉黑时返回 ErrNotBlocked；FriendsOf 与 BlockedOf 按名称升序返回，Stats 统计玩家数、好友边、待确认数与拉黑边数；PendingOf 只返回该玩家发起的待确认请求。

快照补充：Snapshot 保存好友关系、待确认请求、拉黑名单与拒绝冷却，Restore 后 IsFriend、PendingOf、BlockedOf 与 Stats 一致；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：建立好友时必须同时写入双方关系，失败则两侧都不变（原子性）；同一请求号只登记一次，双方互发请求按请求号较小者合并为已确认（幂等/顺序）；好友数与拉黑名单条数都有上限（上限/预算）；同一对玩家的并发确认只能产生一条关系，落败方失败关闭（并发）。

请交回同帧互发的确认请求号、拉黑前后的待确认与好友差异，以及好友数达到上限时的失败状态。

## 运行方式

```bash
go test ./...
```
