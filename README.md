# batch63-go-game-render-07

模块路径：`gsb/batch63-go-game-render-07`
包名：`task`
实现文件：`point_chunk_lod_selector.go`
用例目录：`tests/`

## 题面

同一片点云在中远景出现了块状跳变：上一帧还完整的块在下一帧整块消失，相邻块之间又出现重复绘制；相机横向移动时，距离相近的两个块谁先拿到点预算还会随登记顺序变化。更严重的是，块内抽样每次返回不同的点，回放同一帧得到不同的绘制集合。需要在模块 `gsb/batch63-go-game-render-07` 的文件 `point_chunk_lod_selector.go` 中实现包名 `task`、核心类型 `PointChunkLodSelector` 的分块 LOD 选择：登记分块与点、按屏幕投影面积和距离评分、在总点预算内安排每块点数，并按固定步长做确定性抽样。

公开接口：NewPointChunkLodSelector(cfg PointChunkConfig) *PointChunkLodSelector；ValidatePointChunkConfig(cfg PointChunkConfig) error；Config() PointChunkConfig；Configure(cfg PointChunkConfig) error；RegisterChunk(desc ChunkDesc) error；RemoveChunk(chunkID int) error；Chunk(chunkID int) (ChunkDesc, bool)；ChunkIDs() []int；SetCamera(cam Camera) error；PlanFrame(frame uint64, budget int) (FramePlan, error)；Allocation(chunkID int) (ChunkAllocation, bool)；SampledPointIDs(chunkID int) ([]int, error)；Stats() SelectorStats；Reset() error；Snapshot() ([]byte, error)；Restore([]byte) error。

需要落地的行为：
1. 每帧总点预算与单块最小点数必须为正；预算为负或超过配置硬上限返回 ErrInvalidBudget，未设置相机时规划返回 ErrNoCamera，Configure 被拒绝时原配置不变。
2. 分块登记要求编号非负且唯一、半径与点密度为正、点列表非空且点编号在块内唯一；重复编号返回 ErrChunkExists，非法描述返回 ErrInvalidChunk。
3. 相机的前向与上方向必须非零且不平行，视场角、宽高比与近远裁剪面必须合法，否则 SetCamera 返回 ErrInvalidCamera。
4. 每帧按包围球在屏幕上的投影面积与到相机的距离给块打分，点密度参与分数；分数相同的块按块编号升序排列。
5. 可见块按分数从高到低依次获得点数，直到总预算用完；没有获得任何点数的块不写入抽样结果。
6. 包围球完全落在视锥外的块分数为零，不消耗预算，也不按距离远近得到负分。
7. 块内可绘制点数由该块获得点数与块内实际点数共同决定；获得点数不少于块内点数时整块绘制。
8. 抽样按块内点序号的固定步长进行，步长由块内点数与该块获得点数确定，抽样相位由帧号决定；获得点数不超过块内点数时，选出的点必须正好等于获得点数，且块内点的相对顺序必须保持。
9. 抽样步长按点序号取模，不按点坐标重新排序；同一块的点列表被重新排列会改变被选中的点。
10. 同一帧号、同一相机与同一预算必须产生逐块相同的点数与逐点相同的抽样结果；不同帧可以改变抽样相位。
11. 预算不足以给任何块安排最小点数时，所有块的点数都为零，不强行给首个块授予点数。
12. 快照必须保留分块表、点列表、相机、预算安排与抽样相位；恢复后从下一帧继续，损坏的载荷返回 ErrBadSnapshot 且现有内容不变；Reset 清空分块、相机、帧计划与统计但保留配置。

硬约束：同一帧号、同一相机与同一预算产生逐块相同的点数与逐点相同的抽样结果（确定性/顺序）；全帧绘制点数有硬上限，安排按分数降序且同分按块编号升序，超出预算的块点数为零（上限/预算）；分块表、预算安排与抽样相位进入快照，恢复后从下一帧继续（快照/恢复）。

请交回同分块的编号优先顺序、抽样点编号序列，以及预算耗尽后各块的点数表。

## 运行方式

```bash
go test ./...
```
