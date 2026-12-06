# batch63-go-game-render-02

模块路径：`gsb/batch63-go-game-render-02`
包名：`task`
实现文件：`polygon_ear_triangulator.go`
用例目录：`tests/`

## 题面

带孔的地面轮廓在网格生成后，孔的位置被面片盖住，靠近孔边出现互相重叠的薄片；含共线点的轮廓会吐出零面积面片，索引缓冲里出现看不见却参与碰撞的三角形；同一份轮廓在不同机器上得到的面片数量也不一致。范围是 gsb/batch63-go-game-render-02 的 polygon_ear_triangulator.go，核心类型 PolygonEarTriangulator，负责外轮廓与孔洞登记、孔洞桥接、耳的判定与发射，并在预算内封存结果。

公开接口：NewPolygonEarTriangulator(cfg TriangulatorConfig) *PolygonEarTriangulator；Config() TriangulatorConfig；RegisterOuter(points []Point) error；RegisterHole(points []Point) error；Triangulate() (TriangulateReport, error)；Triangles() []Triangle；Bridges() []Bridge；Ring() []Point；Stats() TriangulatorStats；Snapshot() ([]byte, error)；Restore(data []byte) error；Reset()。

需要落地的行为：
1. 外轮廓必须至少三个点、坐标有限且面积非零，否则 ErrInvalidContour；顶点按提交顺序保留，首尾不重复；重复登记外轮廓返回 ErrOuterExists。
2. 孔洞必须在外轮廓登记之后提交，顶点的数量和面积要求同上，空点列同样视为无效；未登记外轮廓时提交孔洞返回 ErrNoOuter；重复登记同一个孔洞不做去重，按新的孔洞计入。
3. 外轮廓与孔洞统一整理为逆时针顶点环，相邻重复点只保留一个；孔洞按最右点（X 最大，X 相同取 Y 最小）向当前外环桥接，形成一个单环后再进入耳切。
4. 耳判定要求该顶点为凸、三角形内不含同环其他顶点、且发射边不跨越桥接边；合法的耳按最小内角与顶点编号全序选出并发射。
5. 共线三点不构成耳，轮廓收缩后新形成的共线点同样跳过。
6. 孔洞与外轮廓共用一个顶点时按已桥接处理，不再重复桥接。
7. 耳判定只检查同环顶点是否落在三角形内，桥接边上的对顶点不算落入。
8. 每次三角化按登记顺序为未桥接的孔洞补桥，单次最多补 MaxBridgesPerRun 条；该值非正表示不限制；补桥只改变环结构，不清空已发射三角形。
9. 桥接完成后每次最多发射 MaxTrianglesPerRun 个三角形；剩余轮廓保持未处理，下一次三角化继续。
10. Triangles 按发射顺序返回，Bridges 按桥接顺序返回；同一轮廓与同一预算产生逐三角形相同的顶点序，不依赖遍历起点。
11. Snapshot 包含顶点环、桥接边、已发射三角形与两个游标；Restore 后从下一个耳继续，最终结果与一次跑完相同。
12. Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot；完成后再次三角化不新增三角形。

硬约束：同一轮廓、同一孔洞与同一预算必须得到逐三角形相同的顶点序，耳的取舍与登记顺序无关，并且不读取外部时钟或随机源（确定性/顺序）；顶点环、桥接边与已发射三角形必须随快照往返，恢复后从下一个耳继续（快照/恢复）；单次三角化的三角形发射数与桥接数都受预算约束，超出预算的轮廓保持未处理且不改动已发射结果（上限/预算）。

请交回方形孔洞的总面积与外轮廓面积之差、两个孔洞的桥接计数，以及预算耗尽前后的剩余轮廓。

## 运行方式

```bash
go test ./...
```
