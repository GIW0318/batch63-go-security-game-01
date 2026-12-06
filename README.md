# batch63-go-game-av-07

模块路径：`gsb/batch63-go-game-av-07`
包名：`task`
实现文件：`flicker_correction_planner.go`
用例目录：`tests/`

## 题面

回放录像时画面出现稳定周期的明暗跳动：估算器把场景切换当成一次强闪烁，候选频率频繁跳变，增益在若干帧后顶到上限仍继续放大，暗部被压成一片。观测窗口没有上限，同一帧的采样个数越多估计越偏向新数据。同一段录像在两台机器上估计出的周期不同，回放时亮度漂移的位置也不一致。需要修复模块 gsb/batch63-go-game-av-07 中文件 flicker_correction_planner.go、包名 task、核心类型 FlickerCorrectionPlanner 的闪烁周期估计与逐帧反相校正。

公开接口：NewFlickerCorrectionPlanner(cfg FlickerConfig) *FlickerCorrectionPlanner；Config() FlickerConfig；Observe(frame int, mean float64, samples int) error；Estimate() (FlickerEstimate, error)；LastEstimate() (FlickerEstimate, bool)；ApplyGain(frame int) (FrameGain, error)；SceneCut(frame int) error；Reset() error；Stats() FlickerStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. Observe 的帧号必须严格递增且不为负，亮度均值必须大于零且不超过一，采样个数必须为正；违反分别返回 ErrFrameOrder 或 ErrInvalidSample，失败不改变观测窗口。
2. 单帧参与统计的采样个数受 MaxSamplesPerFrame 限制，超出部分不计入累计；观测窗口受 WindowFrames 限制，满窗后丢弃最早帧，只保留最近的帧。
3. Estimate 至少需要四条观测，并且存在一个候选周期能覆盖两个完整周期；不满足返回 ErrNotEnoughObservations，不产生估计。
4. 对每个候选周期按帧号相位归并观测，比较各候选对当前窗口的解释程度，选残差最小的候选；候选周期必须为正，配置不合法返回 ErrInvalidConfig。
5. 相位取平均亮度最低的相位桶；多个桶平均亮度相同时取桶号较小者；相位桶的平均亮度随估计结果一并返回。
6. 两个候选的残差完全相同时选择候选序列中靠前的候选，不按最后一个参与比较的候选覆盖；同一窗口重复估计得到相同结果。
7. 每帧校正增益由整体平均亮度与所在相位桶平均亮度之比得到，并钳制在 MinGain 与 MaxGain 之间；没有有效估计时 ApplyGain 返回 ErrNoEstimate。
8. ApplyGain 记录最近一次增益并返回帧号与相位桶；帧号非负，落在哪个相位桶由周期取模决定。
9. 增益触到上限后不再随观测继续放大，但相位仍按帧号推进；触到下限时同理，增益不得越过配置边界。
10. SceneCut 清空观测窗口与当前估计，但保留最近增益；此后增益按 GainSlewPerFrame 向一回落，不瞬间归零，新帧从切换后重新累积。
11. Snapshot 保存配置、观测窗口、当前估计与增益状态，Restore 后统计、估计与后续增益一致；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变；Reset 清空全部状态并回到初始增益。Stats 返回观测条数、采样总数、最早与最新帧号、候选个数、是否已有估计、当前周期与最近增益；LastEstimate 只返回最近一次成功估计，不重新计算。

硬约束：同一亮度序列、同一候选集合与同一窗口长度必须得到相同的周期、相位与增益序列（确定性/顺序）；观测窗口与单帧采样个数都有上限，超出部分不进入估计（上限/预算）；观测窗口、估计与增益必须随快照往返，恢复后从下一帧继续（快照/恢复）。

请交回场景切换前后的观测窗口差异、候选周期的残差对比，以及增益触到边界后的后续帧增益。

## 运行方式

```bash
go test ./...
```
