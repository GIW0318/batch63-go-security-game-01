# batch63-go-game-av-04

模块路径：`gsb/batch63-go-game-av-04`
包名：`task`
实现文件：`dirty_region_refresh_planner.go`
用例目录：`tests/`

## 题面

视频编码前的刷新阶段出现残影：变化区域只刷新了一部分，剩下的块没有保留脏标记，下一帧直接按旧基准输出；相邻脏块被拆成许多小矩形，刷新面积统计对不上；跨条带的脏块被合并后覆盖了未变化区域。刷新统计与实际变化的像素面积长期偏差，编码器无法据此判断本帧负载。需要在模块 gsb/batch63-go-game-av-04 的文件 dirty_region_refresh_planner.go 中实现包名 task、核心类型 DirtyRegionRefreshPlanner 的帧间变化区域刷新规划，输入是基准帧与当前帧的灰度像素、块大小、条带高度、差异阈值与面积预算，输出是本帧刷新的矩形、延迟矩形与剩余脏块数。

公开接口：NewDirtyRegionRefreshPlanner(cfg RefreshConfig, width, height int) (*DirtyRegionRefreshPlanner, error)；Config() RefreshConfig；SetReference(frame FrameBuffer) error；SubmitFrame(frame FrameBuffer) (RefreshResult, error)；DirtyBlocks() []DirtyBlock；PendingRects() []RefreshRect；ReferencePixel(x, y int) (uint8, bool)；LastResult() (RefreshResult, bool)；Stats() RefreshStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 配置校验：块大小与条带高度必须为正，画面宽高必须能被块大小整除，差异阈值与面积预算不得为负；不满足返回 ErrInvalidRequest。
2. 基准帧与提交帧的宽高和像素数量必须匹配规划器尺寸，否则返回 ErrFrameMismatch，基准与脏状态不变。
3. 逐块比较当前帧与基准帧，块差异为块内像素绝对差之和；差异严格大于阈值才标为脏块，恰好等于阈值按未变化处理。
4. 已标记但未刷新的脏块保留到下一帧，不因当前像素与基准相同而消失。
5. 同一条带内按行优先把相邻脏块合并成不重叠矩形；矩形不跨条带。
6. 矩形按变化量降序、面积降序、纵坐标升序、横坐标升序排列，同一输入必须得到同一顺序。
7. 每帧刷新面积按像素计，受面积预算截断；只刷新能完整放下的矩形，不做部分刷新。
8. 预算不足时整个矩形保留为待刷新并累加延迟计数；未刷新矩形的脏块保持脏标记。
9. 已刷新区域才更新基准帧像素；未刷新区域不更新基准帧，下一帧仍与旧基准比较。
10. ReferencePixel 返回基准帧像素及是否在界内；DirtyBlocks 与 PendingRects 返回当前保留的脏块与延迟矩形。
11. Stats 返回提交帧数、累计脏块数、刷新矩形数、延迟矩形数与刷新像素数；LastResult 返回最近一帧结果。
12. 快照保存基准帧、脏块位图、待刷新矩形与统计；恢复后不得重复刷新已提交区域；空载荷或无法识别的载荷返回 ErrBadSnapshot 且状态不变。

硬约束：同一对帧、同一块大小与同一预算必须产生相同的刷新矩形集合与次序（确定性/顺序）；每帧刷新像素面积有硬上限，超出按排序结果截断且未刷新块保持脏标记（上限/预算）；基准帧、脏块位图与待刷新矩形必须随快照往返，恢复后不重复刷新已提交区域（快照/恢复）。

请交回相邻脏块合并后的矩形、预算只够一个矩形时的延迟块数量，以及快照恢复后的待刷新矩形与基准像素。

## 运行方式

```bash
go test ./...
```
