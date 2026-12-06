# batch63-go-game-av-03

模块路径：`gsb/batch63-go-game-av-03`
包名：`task`
实现文件：`quantization_matrix_planner.go`
用例目录：`tests/`

## 题面

量化矩阵在帧中间被切换，前半帧与后半帧拿到不同的缩放表，画面中段出现一圈可见的条带；平坦块与纹理块被赋予同一个 QP，暗部细节被抹平而纹理区反而糊成块；某帧的 QP 偏移次数没有上限，码率突然冲高。需要在模块 gsb/batch63-go-game-av-03 的文件 quantization_matrix_planner.go 中实现包名 task、核心类型 QuantizationMatrixPlanner 的量化矩阵与块级 QP 规划，输入是帧头、已登记的矩阵表与逐块活动度，输出是逐块分类、偏移与有效 QP。

公开接口：NewQuantizationMatrixPlanner(cfg QPConfig) (*QuantizationMatrixPlanner, error)；Config() QPConfig；RegisterMatrix(matrix QuantMatrix) error；MatrixFor(imageType, resolutionClass string) (QuantMatrix, bool)；RequestMatrixSwitch(name string) error；CurrentMatrix() string；BeginFrame(header QPFrameHeader) error；PlanBlock(block QPBlock) (QPBlockPlan, error)；EndFrame() (QPFrameSummary, error)；CommittedQP(blockID int) (int, bool)；Stats() QPStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 配置校验：最小 QP 不得大于最大 QP，偏移预算不得为负，平坦阈值不得大于纹理阈值；不满足返回 ErrInvalidRequest。
2. 矩阵登记要求名称、图像类型、分辨率类别非空且权重表非空；同名重复登记返回 ErrMatrixExists；MatrixFor 按图像类型与分辨率类别查表。
3. BeginFrame 要求当前没有活动帧，帧号非负，基准 QP 落在零到六十三之间，并且图像类型与分辨率类别已登记矩阵；任一不满足返回对应错误，且不改变当前矩阵。
4. 矩阵切换请求只在下一次帧开始时生效一次，之后的帧回到按图像类型与分辨率类别查表。
5. 活动度小于等于平坦阈值且没有边界标记的块为平坦块，取平坦偏移；活动度大于纹理阈值的块为纹理块，取纹理偏移；两者之间为中性块，偏移为零。
6. 活动度恰好等于平坦阈值时按平坦块处理，取较低偏移。
7. 边界标记优先于活动度分类：带边界标记的块取边界偏移，不再按纹理块提高 QP。
8. 有效 QP 等于基准 QP 加偏移后钳制到允许区间；发生钳制时记录钳制计数，块仍按已调整处理。
9. 每帧偏移预算限制非零偏移的块数；预算耗尽后，后续非零偏移块沿用基准 QP，标记预算耗尽且不占用后续预算；偏移为零的块不消耗预算。
10. 同一帧内重复规划同一个块返回 ErrBlockCommitted，已提交 QP 不回改也不消耗预算。
11. EndFrame 返回帧号、矩阵名、基准 QP 与逐块分类和有效 QP；没有活动帧时返回 ErrNoActiveFrame；封存后已提交 QP 仍可查询。
12. 快照保存矩阵表、当前矩阵、活动帧游标、已提交 QP 与统计；恢复后从下一块继续，不重复规划已封存块；空载荷或无法识别的载荷返回 ErrBadSnapshot 且状态不变。

硬约束：同一帧基准 QP、同一矩阵与同一块分类必须产生逐块相同的有效 QP（确定性/顺序）；每帧 QP 偏移调整次数有硬上限，超出预算的块沿用基准 QP 且不占用后续预算（上限/预算）；当前矩阵、块游标与已提交 QP 必须随快照往返，恢复后从下一块继续（快照/恢复）。

请交回平坦块与纹理块的有效 QP 差异、预算耗尽后第 2、3 个块的 QP 结论，以及快照恢复后剩余块与连续规划是否逐块一致。

## 运行方式

```bash
go test ./...
```
