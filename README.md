# batch63-go-game-render-10

模块路径：`gsb/batch63-go-game-render-10`
包名：`task`
实现文件：`film_grain_synthesizer.go`
用例目录：`tests/`

## 题面

同一镜头连续两帧的颗粒纹理完全不同，回放时画面上的颗粒每帧重新跳变；同一帧内纯黑区域也被叠上了明显颗粒，而中间调反而偏弱；彩色颗粒在强度参数较低时三个通道仍然各自独立，通道相关性完全不受参数控制。另有部分像素在预算耗尽后仍被改写，导致画面局部出现未受控的噪声斑块。需要在模块 `gsb/batch63-go-game-render-10` 的文件 `film_grain_synthesizer.go` 中实现包名 `task`、核心类型 `FilmGrainSynthesizer` 的胶片颗粒合成：镜头种子派生、多倍频噪声、亮度映射、通道混合与逐帧像素预算。

公开接口：NewFilmGrainSynthesizer(cfg GrainConfig) *FilmGrainSynthesizer；ValidateGrainConfig(cfg GrainConfig) error；Config() GrainConfig；SetLens(lensID string) error；LensID() string；AdvanceFrame() uint64；CurrentFrame() uint64；SetColorIntensity(intensity float64) error；SetMaxPixelsPerFrame(n int) error；SetCurve(curve []CurvePoint) error；Curve() []CurvePoint；ApplyPixel(x, y int, color PixelColor) (GrainPixel, error)；ApplyPixels(pixels []PixelSample) ([]GrainPixel, error)；FrameInfo() (GrainFrameInfo, bool)；Stats() GrainStats；Reset() error；Snapshot() ([]byte, error)；Restore([]byte) error。

需要落地的行为：
1. 每帧像素预算、倍频层数与彩色强度必须落在合法范围；非法配置返回 ErrInvalidConfig，强度越界或 SetMaxPixelsPerFrame 拒绝非正值时同样返回 ErrInvalidConfig。
2. 镜头标识不能为空；未设置镜头时 ApplyPixel 与 ApplyPixels 返回 ErrNoLens，像素颜色含非有限值时返回 ErrInvalidPixel。
3. 每帧的种子由镜头标识与帧号共同派生；同一镜头、同一帧号与同一参数产生逐像素相同的颗粒。
4. 帧推进只把帧号加一并清空该帧的像素缓存与已处理计数；切换镜头重新派生种子，但帧号保持当前值继续，不回到零。
5. 颗粒由多个倍频的噪声叠加得到，倍频层数由配置决定；同一像素坐标与同一帧号得到相同噪声。
6. 亮度映射曲线按像素亮度查表得到颗粒幅度，默认曲线在中间调最强；自定义曲线按亮度升序给出，幅度不得为负。
7. 亮度映射在纯黑与纯白处为零，颗粒只叠加在中间亮度区间。
8. 彩色颗粒的三通道相关性由强度参数决定；强度为零时三通道同相，强度为一才完全去相关，中间取值按比例混合。
9. 每帧处理的像素数有硬上限；超出预算的像素保持原色且不消耗后续预算，处理结果标记为未处理。
10. 同一帧内重复请求同一像素返回缓存的颗粒，不重复消耗预算；缓存命中计入复用计数。
11. 快照必须保留镜头标识、帧号、映射曲线、已处理计数与像素缓存；恢复后同一帧重复请求返回同一颗粒，损坏的载荷返回 ErrBadSnapshot 且现有内容不变。
12. 批量应用先检查整批像素坐标与颜色，任一项非法就整体拒绝，不处理任何像素；Reset 清空镜头、帧号、曲线、缓存与统计但保留配置。

硬约束：同一镜头标识、同一帧号与同一参数产生逐像素相同的颗粒值（确定性/帧序）；每帧处理的像素数有硬上限，超出预算的像素保持原色且不消耗后续预算（上限/预算）；当前镜头标识、帧号与映射曲线进入快照，恢复后同一帧重复请求返回同一颗粒（快照/恢复）。

请交回同一帧重复请求的颗粒对照、预算耗尽前后的像素处理标记，以及自定义曲线下的幅度查表结果。

## 运行方式

```bash
go test ./...
```
