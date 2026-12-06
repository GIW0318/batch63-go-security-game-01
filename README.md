# batch63-go-game-other-03

模块路径：`gsb/batch63-go-game-other-03`
包名：`task`
实现文件：`leaderboard_segment_arbiter.go`
用例目录：`tests/`

## 题面

排行榜在赛季中期出现名次错乱：同分玩家被排成连续名次，跨段并列在各自分段都显示第一，合并后又出现两个第三名；榜满时新成绩挤掉不该淘汰的玩家，较低成绩却未被拒绝；赛季封存后旧榜单仍能查询，恢复快照后分段与档案对不上。需要修复模块 gsb/batch63-go-game-other-03 中文件 leaderboard_segment_arbiter.go、包名 task、核心类型 LeaderboardSegmentArbiter 的分段快照、并列名次、跨段合并与赛季重置。

公开接口：NewLeaderboardSegmentArbiter(cfg SegmentConfig) *LeaderboardSegmentArbiter；Config() SegmentConfig；Submit(playerID string, score int64, frame int) error；RankOf(playerID string) (RankRow, bool)；Top(limit int) ([]RankRow, error)；BuildSegments() ([]SegmentView, error)；Segments() []SegmentView；Segment(segmentID int) (SegmentView, bool)；MergeSegments(leftID, rightID int) (MergeResult, error)；BeginSeason(frame int) (SeasonResetResult, error)；Season() int；Archive(season int) (SeasonArchive, bool)；Stats() LeaderboardStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1) 单段条数、段数与赛季帧长都必须为正，否则返回 ErrInvalidConfig 且状态不变，非法配置不能用于提交、分段、合并或赛季重置。
2) 玩家编号非空、成绩与帧号非负，违反返回 ErrInvalidEntry；帧号小于最近成功提交帧返回 ErrFrameSequence，失败时榜单、分段与修订号不变。
3) 每名玩家只保留最好成绩；更低成绩返回 ErrScoreNotImproved 且名次不变，同分只推进最后帧号，更高成绩替换并推进修订号。
4) 按成绩降序、同分按玩家编号升序；名次采用竞争名次，同分共享且后一名次跳号，如 100、100、50 对应 1、1、3。
5) 总条数受单段条数乘段数限制；榜满时只有优于末位的新成绩可挤掉末位，其余返回 ErrBoardFull 且榜单不变，已有玩家更新不占新名额。
6) BuildSegments 按名次顺序切成连续分段，每段至多单段条数，段号从零起；快照记录修订号、首尾名次、全局与段内名次及跨段同分标记，榜单未变时重复构建结果相同。
7) 提交后旧分段快照立即过期但仍可读，过期快照不能合并，MergeSegments 返回 ErrStaleSegment，重建后才能合并。
8) MergeSegments 要求两段存在且相邻，不存在的段返回 ErrSegmentNotFound，非相邻返回 ErrSegmentNotAdjacent；合并后按整体重算竞争名次，右段与左段末位同分的条目共享名次，并记录跨段并列条数与名次偏移。
9) 帧号达到赛季起点加赛季帧长后才允许重置，否则返回 ErrSeasonNotDue；重置把成绩与新分段快照封存，清空榜单、分段与合并记录，赛季号加一，重置帧成为新起点。
10) 档案按赛季号保存封存时的名次、分段快照与起止帧；不存在的赛季返回 false，返回副本，外部修改不影响内部记录。
11) 快照保存配置、赛季、起点帧、最后帧、修订号、成绩、分段、合并记录与档案；恢复后各查询结果与快照一致，损坏载荷返回 ErrBadSnapshot 且状态不变。Stats 返回赛季、条目数、段数、修订号、本季提交数、合并数、封存赛季数与封存条目数；Top 负数返回 ErrInvalidLimit。

硬约束：提交、淘汰与分段失效在同一临界区完成，同一玩家并发提交只允许一次改写名次，快照不得半新半旧（原子性/并发）；总条数受单段条数与段数上限约束，榜满只收更优成绩（上限/预算）；排序、并列、段边界与合并名次必须确定，快照完整往返赛季、分段、合并记录与档案，损坏载荷不改状态（确定性/顺序、快照/恢复）。

请交回并列名次口径、跨段合并前后的名次差异，以及封存与恢复后的档案内容。

## 运行方式

```bash
go test ./...
```
