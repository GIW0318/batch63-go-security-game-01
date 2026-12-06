# batch63-go-game-render-08

模块路径：`gsb/batch63-go-game-render-08`
包名：`task`
实现文件：`voxel_conservative_binner.go`
用例目录：`tests/`

## 题面

同一帧内三角形写入体素网格后，跨帧边界出现了残缺：预算在中途耗尽时，有的三角形只写入了部分体素，下一帧仍能看到这些半截结果；另一个帧里，多个三角形命中同一体素，最终法线完全来自最后写入的那个三角形，面积权重没有累积。还有退化三角形占用了写入预算，导致后续本应写入的三角形被整块丢掉。需要在模块 `gsb/batch63-go-game-render-08` 的文件 `voxel_conservative_binner.go` 中实现包名 `task`、核心类型 `VoxelConservativeBinner` 的保守体素化：三角形登记、保守包围范围、逐体素重叠判定、属性累积、预算裁决与整帧提交。

公开接口：NewVoxelConservativeBinner(cfg BinnerConfig) *VoxelConservativeBinner；ValidateBinnerConfig(cfg BinnerConfig) error；Config() BinnerConfig；Configure(cfg BinnerConfig) error；SetGrid(origin Vec3, cellSize float64, dims [3]int) error；Grid() (Vec3, float64, [3]int, bool)；SubmitTriangle(t Triangle) error；RemoveTriangle(triangleID int) error；Triangles() []Triangle；BuildFrame(frame uint64) (FrameResult, error)；Voxel(x, y, z int) (VoxelCell, bool)；Voxels() []VoxelCell；LastFrame() (FrameResult, bool)；Stats() BinnerStats；Reset() error；Snapshot() ([]byte, error)；Restore([]byte) error。

需要落地的行为：
1. 单帧写入体素上限必须为正；非法配置返回 ErrInvalidConfig，Configure 被拒绝时原值不变；未设置网格时 BuildFrame 返回 ErrNoGrid。
2. 网格原点必须有限、单元尺寸为正、三轴维数为正；SetGrid 失败时保留原网格。
3. 三角形编号非负且唯一，顶点与法线必须有限，法线不得为零向量，材质编号不得为负；重复编号返回 ErrTriangleExists，非法三角形返回 ErrInvalidTriangle。
4. 每个三角形先求覆盖网格单元的保守包围范围，再对范围内每个单元做三角形包围范围与单元包围盒的闭区间重叠判定。
5. 三角形与体素只在一个角点接触时仍算命中，不因接触面积为零而跳过。
6. 三顶点共线的退化三角形不做重叠判定，也不消耗体素写入预算。
7. 命中体素按三角形面积权重累积法线、材质与命中次数；同一体素在同一帧内被多个三角形命中时权重相加，不按最后写入覆盖。
8. 单帧新增体素数不得超过上限；某三角形会使新增体素超出预算时，该三角形整体跳过，其覆盖的体素不写入任何部分结果。
9. 预算耗尽后剩余三角形整体跳过，被跳过三角形覆盖的体素保持上一帧已提交的值；不出现部分三角形已写、部分未写。
10. 一帧的所有待写体素在帧末一次性提交；提交失败或帧被拒绝时网格保持上一帧内容。
11. 同一三角形表、同一网格与同一预算必须产生逐体素相同的属性累积结果，三角形按提交顺序参与裁决；Reset 清空三角形、体素、帧记录与统计，但保留网格与配置。
12. 快照必须保留网格、已提交体素、待提交三角形与统计；恢复后从下一帧继续，损坏的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：一帧的体素写入要么整体提交，要么保持上一帧内容，不出现部分三角形已写、部分未写（并发/原子）；单帧写入体素数有硬上限，超出预算的三角形整体跳过且不占用后续预算（上限/预算）；同一三角形表、同一网格分辨率与同一预算产生逐体素相同的属性累积结果（确定性/顺序）。

请交回跨单元三角形的命中体素表、预算耗尽时被跳过三角形及其上一帧体素值，以及退化三角形不占预算的计数。

## 运行方式

```bash
go test ./...
```
