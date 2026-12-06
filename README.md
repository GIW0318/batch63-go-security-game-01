# batch63-go-game-av-02

模块路径：`gsb/batch63-go-game-av-02`
包名：`task`
实现文件：`stereo_width_balancer.go`
用例目录：`tests/`

## 题面

立体声总线在低频段出现相位抵消：踢鼓和贝斯的侧分量被推到左右反相，折叠到单声道后几乎消失；折叠峰值超标时整帧削波；宽度保护把目标宽度一起改小，下一帧再也回不到预期宽度。混音师只能在总线上反复手调，耳机与音箱两种回放仍对不上。需要在模块 gsb/batch63-go-game-av-02 的文件 stereo_width_balancer.go 中实现包名 task、核心类型 StereoWidthBalancer 的分频段立体声宽度处理，输入是按低、中、高三个频段拆好的左右样本，输出是重建后的样本、实际应用宽度与回退比例。

公开接口：NewStereoWidthBalancer(cfg StereoConfig) (*StereoWidthBalancer, error)；Config() StereoConfig；SetTargetWidth(width float64) error；TargetWidth() float64；CurrentWidth() float64；ProcessFrame(frame BandFrame) (StereoResult, error)；BandWidth(band Band) float64；LastResult() (StereoResult, bool)；Stats() StereoStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 目标宽度、平滑步长与两个峰值上限都必须为正，样本值与目标宽度必须是有限数；否则返回 ErrInvalidRequest，配置与统计都不变化。
2. ProcessFrame 要求帧号非负；低、中、高三个频段的样本切片可以为空，但不得包含非有限值。
3. 每个样本对先分解为中分量与侧分量：中分量为左右之和的一半，侧分量为左右之差的一半。
4. 低频段的侧分量增益恒为零，不受目标宽度与平滑步长影响。
5. 中频与高频的侧分量按当前帧应用宽度缩放；目标宽度为零时只保留中分量，镜像相位输入也不产生侧分量。
6. 当前宽度从零开始，每帧向目标宽度移动不超过平滑步长；首帧按移动后的宽度处理。
7. 侧分量峰值超过上限时，当前帧整体按上限与峰值的比例回退宽度，记录回退比例并累加侧峰值命中计数。
8. 折叠峰值按中分量绝对值加侧分量绝对值取最大值，超过折叠上限时同样回退当前帧宽度。
9. 回退只作用于当前帧输出：当前宽度保留平滑后的值，目标宽度不变，下一帧从保留的宽度继续平滑。
10. 输出左右声道由中分量与缩放后的侧分量重建；结果按低、中、高三个频段分别返回样本、宽度与峰值。
11. BandWidth 返回上一帧各频段实际使用的增益；CurrentWidth 返回平滑后的宽度；TargetWidth 返回目标宽度；LastResult 返回最近一帧结果。
12. 快照保存当前宽度、三段增益、最近一帧结果与统计；恢复后下一帧从保存的宽度继续平滑，不得回到零；空载荷或无法识别的载荷返回 ErrBadSnapshot 且状态不变。

硬约束：同一输入帧、同一目标宽度与同一平滑步长必须产生相同的左右输出与回退比例（确定性/顺序）；侧分量与折叠峰值各有硬上限，超限只回退当前帧应用宽度，不改变目标宽度（上限/预算）；当前宽度、三段增益与统计必须随快照往返，恢复后从保存的宽度继续（快照/恢复）。

请交回目标宽度为二时中高频的缩放结果、一次侧峰值回退前后的应用宽度，以及快照恢复后下一帧的平滑宽度。

## 运行方式

```bash
go test ./...
```
