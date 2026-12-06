# batch63-go-game-av-05

模块路径：`gsb/batch63-go-game-av-05`
包名：`task`
实现文件：`deblock_edge_filter.go`
用例目录：`tests/`

## 题面

去块滤波在编码块边界留下阶梯：强度为零的边界也被改写，平坦区域反而被磨出波纹；最外层画面边界被算进预算，内部边界提前耗尽；两侧量化参数相差很大时强度直接跳到最高档，边缘被过度平滑。需要在模块 gsb/batch63-go-game-av-05 的文件 deblock_edge_filter.go 中实现包名 task、核心类型 DeblockEdgeFilter 的边界强度判定与样本修正，输入是逐帧的块边界表，输出是逐边界的强度、修正后样本与处理结论。

公开接口：NewDeblockEdgeFilter(cfg DeblockConfig) (*DeblockEdgeFilter, error)；Config() DeblockConfig；BeginFrame(frameID int) error；SubmitEdge(edge BlockEdge) (EdgePlan, error)；EndFrame() (DeblockFrameResult, error)；StrengthFor(edge BlockEdge) int；CorrectSamples(edge BlockEdge, strength int) ([]int, error)；PendingEdges() []BlockEdge；BudgetRemaining() int；ActiveFrame() (int, bool)；Stats() DeblockStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 配置校验：边界预算、量化参数差阈值与强度上限不得为负，每侧样本数必须为正；不满足返回 ErrInvalidRequest。
2. BeginFrame 要求当前没有活动帧且帧号非负；重复开始返回 ErrFrameActive；没有活动帧时提交边界或封存帧返回 ErrNoActiveFrame。
3. 边界强度以两侧量化参数的较小值按每十六一档折算；帧内块加两档，跨运动边界加一档；结果封顶到强度上限。
4. 两侧量化参数差超过阈值时只提高一档，不直接取最高强度。
5. 强度为零的边界不读取、不修改样本，只标记跳过并继续枚举，不占用边界预算。
6. 强度非零时对两侧各固定数量样本向两侧均值收缩，单样本改动量不超过强度值，结果钳制在零到二百五十五之间。
7. 画面最外层边界不参与滤波，不修改样本，也不占用边界预算。
8. 每帧处理的非零强度边界数受预算限制；预算耗尽后的边界保持原样、进入待处理列表并累加延迟计数。
9. 样本长度必须等于每侧样本数的两倍，量化参数在零到六十三之间，样本值在零到二百五十五之间，否则返回 ErrInvalidRequest 且不消耗预算。
10. 边界计划包含边界号、强度、修正后样本、是否调整、是否跳过与是否延迟；强度为零与延迟的边界样本保持原样。
11. EndFrame 返回帧号、逐边界计划与处理、延迟、跳过计数；封存后活动帧清空，待处理边界保留。
12. 快照保存活动帧号、边界游标、已修正样本、预算余量与统计；恢复后从下一边界继续，不得重复修正已处理边界；空载荷或无法识别的载荷返回 ErrBadSnapshot 且状态不变。

硬约束：同一边界表、同一量化参数与同一预算必须产生逐边界相同的修正量（确定性/顺序）；单帧处理的非零强度边界数有硬上限，超出预算的边界保持原样且不占用后续预算（上限/预算）；活动帧号、边界游标、已修正样本与预算余量必须随快照往返，恢复后从下一边界继续（快照/恢复）。

请交回强度为正的边界修正前后样本、预算耗尽后第 2、3 条边界的处理结论，以及快照恢复后剩余边界与连续处理是否逐条一致。

## 运行方式

```bash
go test ./...
```
