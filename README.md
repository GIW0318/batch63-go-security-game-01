# batch63-go-game-av-06

模块路径：`gsb/batch63-go-game-av-06`
包名：`task`
实现文件：`bilingual_cue_pairer.go`
用例目录：`tests/`

## 题面

主副字幕轨在合成后出现错配：同一时段内两条主字幕共用一个副字幕，另一些副字幕明明落在主字幕窗口内却被判为单语，合并行的起止时间还沿用了副字幕的窗口，导致播放器把字幕提前切走。核查发现重叠比例的计算口径在不同条目上不一致，配对提交也出现过一半写入一半回退的情况。需要修复模块 gsb/batch63-go-game-av-06 中文件 bilingual_cue_pairer.go、包名 task、核心类型 BilingualCuePairer 的双语字幕配对与合并显示。

公开接口：NewBilingualCuePairer(cfg PairerConfig) *BilingualCuePairer；Config() PairerConfig；LoadPrimary(cues []Cue) error；LoadSecondary(cues []Cue) error；PlanBatch(limit int) ([]Pairing, error)；Commit(plan []Pairing) error；Rollback() error；MergedLines() []MergedLine；PairingOf(primaryID string) (Pairing, bool)；Stats() PairStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 载入轨道时条目编号必须非空且唯一，窗口起点不小于零、终点大于起点；违反返回 ErrInvalidCue，编号重复返回 ErrDuplicateCue，失败时两条轨道与已提交配对都保持原样。
2. 重叠比例按交集帧数除以两条窗口时长的较小值计算，完全包含记为一；比例达到配置下限即可参与配对，未达到的不进入候选。
3. 主轨条目与副轨条目一对一绑定；一个主条目最多获得一个副条目，一个副条目最多绑定一个主条目，已绑定的条目不再参与后续配对。
4. 候选按重叠比例从高到低排序，比例相同时按主条目编号升序、再按副条目编号升序，保证同一输入得到同一批内次序。
5. 合并行使用主条目的起止窗口，文本由主文本、换行、副文本依次拼接；副条目落在主窗口之外的部分裁掉，并把被裁掉的帧数记录在配对结果里。
6. 未被绑定的主条目仍生成单语显示行，窗口和文本取自主条目；未被绑定的副条目单独成行，窗口和文本取自身；显示行按起点升序、同起点按条目编号升序。
7. PlanBatch 只生成候选，不改变已提交配对；主轨或副轨尚未载入返回 ErrTrackNotReady，limit 非正返回 ErrBatchLimit，下限不在零到一之间返回 ErrInvalidThreshold。
8. 单批参与配对的条目数受配置上限约束，达到上限后剩余候选留到下一次规划，已提交配对不受影响；limit 大于配置上限时按配置上限处理。
9. Commit 先校验整批配对：条目不存在、主条目已绑定、副条目已绑定或同一批内重复使用条目都整批拒绝并返回 ErrPlanConflict，校验失败不写入任何一条。
10. 提交成功后记录本次提交；Rollback 只撤销最近一次提交，恢复该批条目为未绑定并让显示行回到单语；没有可撤销的提交时返回 ErrNothingToRollback。
11. 快照保存两条轨道、已提交配对、提交历史与配置；恢复后配置、统计和显示行与快照一致，已提交条目不会被再次规划。空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。Stats 返回主轨与副轨条数、已提交配对数、未配对条目数与提交次数；PairingOf 只返回已提交的主条目配对。

硬约束：一批配对整体生效或整体不生效，不允许部分条目已绑定而另一部分仍是单语（原子性）；同一输入、同一阈值与同一上限必须产生相同的候选次序、配对结果和显示行次序（确定性/顺序）；单批参与配对的条目数只取配置上限以内的部分，超出部分留到下一批且不改变已提交结果（上限/预算）；同一批配对被并发提交时只能成功一次，其余必须失败关闭（并发）。

请交回重叠比例的判定口径、一批配对被拒绝时的状态快照，以及回滚前后的显示行差异。

## 运行方式

```bash
go test ./...
```
