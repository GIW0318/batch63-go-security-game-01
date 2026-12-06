# batch63-go-game-other-01

模块路径：`gsb/batch63-go-game-other-01`
包名：`task`
实现文件：`cross_platform_link_arbiter.go`
用例目录：`tests/`

## 题面

跨端账号绑定上线后出现三类异常：同一外部账号先后被两个游戏主体绑定成功，同一主体在同一渠道挂了两份绑定；解绑后立刻重新绑定同一外部账号也能通过；进度合并后经验与战力出现翻倍。绑定表、冷却与合并记录在不同步骤分别写入，失败时只回退了一半。需要修复模块 gsb/batch63-go-game-other-01 中文件 cross_platform_link_arbiter.go、包名 task、核心类型 CrossPlatformLinkArbiter 的跨端绑定、解绑冷却与进度合并。

公开接口：NewCrossPlatformLinkArbiter(cfg LinkConfig) *CrossPlatformLinkArbiter；Config() LinkConfig；SubmitBind(reqID, subjectID, channel, externalID string) error；SettleFrame(frame int) ([]LinkOutcome, error)；Unbind(reqID, subjectID, channel string, frame int) error；Resolve(channel, externalID string) (Binding, bool)；SubjectLinks(subjectID string) []Binding；CooldownRemaining(externalID string, frame int) int；SetProgress(subjectID string, fields map[string]string) error；ProgressOf(subjectID string) (map[string]string, bool)；MergeProgress(reqID, targetSubjectID, sourceSubjectID string) (MergeResult, error)；Stats() LinkStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 绑定请求的请求号、主体、渠道与外部账号都必须非空，渠道上限与冷却帧数必须合法；同一请求号重复提交同一内容视为成功，内容不同返回 ErrRequestConflict。
2. 结算时按请求号升序处理全部待结算请求；一个外部账号只能绑定一个主体，先结算者成功，其余返回 ErrExternalTaken 且不写入绑定表。
3. 一个主体在每个渠道至多一份绑定；同一渠道已有绑定时返回 ErrChannelTaken，不覆盖原绑定。
4. 单主体可绑渠道数受 MaxChannelsPerSubject 限制，达到上限后新渠道绑定返回 ErrSubjectChannelLimit；已达上限的主体已有绑定不受影响。
5. 解绑要求主体与渠道存在绑定，否则返回 ErrBindingNotFound；解绑在同一步移除绑定并写入冷却，任一步失败则两者都不变。
6. 同一解绑请求号只结算一次；重复调用不再次移除绑定，也不延长冷却，冷却剩余帧数保持原值。
7. 合并只对双方都已绑定且都未合并过的主体生效；未绑定返回 ErrNotBound，任一方已合并返回 ErrAlreadyMerged，失败不写入合并记录。
8. 字段合并以目标主体为准：双方都有的字段取目标值，源侧独有的字段带入目标并在结果中列出；任何字段都不做数值累加。
9. 同一合并请求号只结算一次，重复调用返回同一结果；合并完成后双方都标记为已合并，不能再次作为目标或源参与合并。
10. 解绑冷却只限制同一外部账号重新绑定，主体绑定其它外部账号或其它渠道不受影响；冷却剩余帧数按当前帧与解绑帧之差计算，过期后归零。
11. Snapshot 保存绑定表、冷却、进度与合并记录，Restore 后解析结果、冷却截止帧与统计一致；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变；ProgressOf 返回副本，调用方修改不影响内部记录。Stats 返回主体数、绑定数、待结算请求数、冷却条数、已合并主体数与渠道数；Resolve 按渠道与外部账号返回当前绑定；SubjectLinks 按渠道名升序返回该主体全部绑定。

硬约束：绑定与解绑必须在同一步更新绑定表与冷却，失败则两者都不变（原子性）；同一外部账号的并发绑定只能有一个成功，其余必须返回已被占用（并发）；同一请求号只结算一次，待结算请求按请求号升序处理（幂等/顺序）；单主体渠道数与冷却帧数都有上限（上限/预算）。

请交回两个主体争用同一外部账号时的结算次序、解绑后的冷却剩余帧数，以及合并结果中被带入的源侧字段。

## 运行方式

```bash
go test ./...
```
