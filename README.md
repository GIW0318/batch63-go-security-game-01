# batch63-go-game-av-01

模块路径：`gsb/batch63-go-game-av-01`
包名：`task`
实现文件：`pitch_correction_scheduler.go`
用例目录：`tests/`

## 题面

音高校正链路在多段人声素材上出现三种异常：清音段的校正量没有归零，下一段起音被上一次的滑音余量拖偏；落在两个半音正中间的基频被吸到较高的半音，整段旋律听起来偏高；超出音域的目标没有回到可用范围，合成器直接输出静音。需要在模块 gsb/batch63-go-game-av-01 的文件 pitch_correction_scheduler.go 中实现包名 task、核心类型 PitchCorrectionScheduler 的逐帧音高校正调度，输入是逐帧的基频、置信度与分析窗数量，输出是本帧相位、目标音高、校正量与八度搬移量。

公开接口：NewPitchCorrectionScheduler(cfg PitchConfig) *PitchCorrectionScheduler；Config() PitchConfig；Reset()；SubmitFrame(frame PitchFrame) (PitchDecision, error)；CurrentTarget() (float64, bool)；CurrentPitch() (float64, bool)；CurrentCorrection() float64；Phase() PitchPhase；SilenceCount() int；Stats() PitchStats；HzToSemitone(hz float64) (float64, error)；SnapSemitone(semitones float64) float64；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 帧号不得为负，基频不得为负，置信度必须落在零到一之间，分析窗数量不得为负；任一条件不满足返回 ErrInvalidRequest，且帧数与各项计数都不变化。
2. HzToSemitone 以参考频率为零半音换算，220、440、880 分别得到负十二、零、十二；基频为零、为负或非有限值时返回 ErrInvalidRequest。
3. SnapSemitone 把半音位置吸附到最近的半音网格；明显靠近某一侧时按该侧取值。
4. 第一个有效帧把当前音高置为检测值、目标置为吸附值，相位为起音，校正量为零。
5. 目标与当前相差三个半音、每帧最多滑音一个半音时，第一帧只移动一个半音并保留两个半音余量，后续帧继续逼近，到位后相位变为保持。
6. 置信度低于门限的帧整体直通：本帧校正量为零、标记为直通并累加直通计数，不推进滑音；目标保持上一次有效值而不是清零。
7. 单帧分析窗数量超过预算时该帧整体直通并标记预算截断，校正不推进；超出的窗口不占用后续帧的预算。
8. 目标吸附后超出音域时按整八度搬移回范围内并记录搬移的八度数；检测到的基频保持原值，滑音进度不从零重来。
9. 基频为零视为清音帧，静音计数加一；连续清音达到释放帧数后清空目标与当前音高，相位变为释放并累加释放计数。
10. 半音位置恰好落在两个半音正中间时吸附到较低半音，不取较高半音。
11. CurrentTarget、CurrentPitch 与 CurrentCorrection 在存在有效目标时返回 true 与有效值；Stats 返回帧数、校正帧数、直通数、截断数与释放数。
12. 快照保存目标、当前音高、校正量、静音计数与统计；恢复后从下一帧继续滑音，不得回到初始位置；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：同一基频序列、同一置信度门限与同一滑音速率必须产生逐帧相同的相位、目标与校正量（确定性/帧序）；单帧分析窗预算与分析窗总数一起决定该帧是否直通，超出预算不得影响后续帧（上限/预算）；目标、滑音位置、静音计数与统计必须随快照往返，恢复后从保存的位置继续（快照/恢复）。

请交回连续三帧的滑音位置与校正量、清音释放前后的目标状态，以及超过分析窗预算那帧的直通计数。

## 运行方式

```bash
go test ./...
```
