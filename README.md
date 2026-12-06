# batch63-go-game-render-01

模块路径：`gsb/batch63-go-game-render-01`
包名：`task`
实现文件：`tangent_frame_builder.go`
用例目录：`tests/`

## 题面

同一套网格在换装与视角切换后出现明显的明暗错位：一座桥的左坡与右坡用了同一副切线，法线贴图在两侧亮暗颠倒；把同一顶点同时用在两张 UV 展开图上的部件，切线被不同展开的方向拉平，细节全部糊掉。范围是 gsb/batch63-go-game-render-01 的 tangent_frame_builder.go，核心类型 TangentFrameBuilder，负责顶点与三角形登记、按 UV 岛与平滑组隔离累积、重建切线帧并封存结果。

公开接口：NewTangentFrameBuilder(cfg TangentConfig) *TangentFrameBuilder；Config() TangentConfig；RegisterVertex(v VertexInput) error；RegisterTriangle(t TriangleInput) error；Rebuild() (RebuildReport, error)；Frame(vertex int, group GroupKey) (TangentFrame, bool)；Frames() []TangentFrame；PendingTriangles() int；Stats() TangentStats；Snapshot() ([]byte, error)；Restore(data []byte) error；Reset()。

需要落地的行为：
1. 顶点编号非负、位置与法线坐标必须有限，法线长度为零视为无效；登记顺序只决定编号，不参与后续排序；重复编号返回 ErrDuplicateVertex。
2. 三角形编号非负且唯一，三个顶点必须已登记，UV 必须有限；重复编号返回 ErrDuplicateTriangle，引用未知顶点返回 ErrUnknownVertex。
3. 三角形按其 UV 岛与平滑组归组，组标识由两者的编号共同构成；同一顶点被不同组引用时各自累积，互不平均，查找时以顶点编号与组标识共同定位，跨组数值不得相互污染。
4. 每个三角形由 UV 行列式求切线方向，以三角形面积作为累积权重；UV 行列式为零的三角形整条跳过。
5. 顶点最终切线对登记法线正交化并归一化；副切线由法线与切线叉乘得到，手性取该组 UV 行列式符号的加权结果；只被跳过三角形引用的顶点用登记法线构造备用切线，不输出零向量。
6. 同一三角形表与同一分组的登记顺序不影响结果；Frames 按组标识与顶点编号升序返回，重复重建得到逐位相同的数值，重建过程不读取外部时钟或随机源。
7. 重建开始后不再接受新的顶点与三角形，登记返回 ErrRebuildClosed；Reset 之后可以重新登记。
8. 单次重建最多处理 MaxTrianglesPerRebuild 个三角形，剩余三角形留给下一次重建；该值非正表示不限制。
9. 单次重建最多提交 MaxVerticesPerRebuild 个顶点帧，未提交的组保持上一次结果并把 Updated 置为假，下一次重建继续提交。
10. RebuildReport 给出本次处理数、跳过数、剩余数、提交帧数、未提交帧数与是否完成；被跳过的三角形只增加跳过计数，不产出帧；完成后再调用重建不改变任何帧。
11. Snapshot 必须包含顶点、三角形、分组累积、已提交帧与三角形游标；Restore 后从下一个未处理三角形继续，结果与一次跑完相同。
12. Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot，拒绝时现有三角形、累积与已提交帧保持不变。

硬约束：同一份三角形表无论在什么登记顺序、分几次重建，最终每个顶点帧的切线与手性都必须逐位相同（确定性/顺序）；三角形游标、累积与已提交帧必须随快照往返（快照/恢复）；单次重建的三角形数与顶点帧数都必须受预算约束，超出部分不提交且不清空已有结果（上限/预算）。

请交回镜像 UV 两侧的手性对照、分批重建与一次重建的帧数值对照，以及快照恢复前后的剩余三角形计数。

## 运行方式

```bash
go test ./...
```
