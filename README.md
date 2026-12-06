# batch63-go-game-dev-18

模块路径：`gsb/batch63-go-game-dev-18`
包名：`task`
实现文件：`rope_link_solver.go`
用例目录：`tests/`

## 题面

长绳被拉长后只回缩一小段，下一次再拉时位置又跳变；链条中段早已越过张力阈值却整条一起断开；剩余超长还没消除，收敛标志却已经置起；同一段在两步之间还会被重复补齐。范围是模块 gsb/batch63-go-game-dev-18 的文件 rope_link_solver.go，包名 task，核心类型 RopeLinkSolver。

公开接口：NewRopeLinkSolver(cfg RopeConfig) *RopeLinkSolver；Config() RopeConfig；AddNode(mass float64, pos Vec2) (int, error)；PinNode(index int) error；AddLink(a, b int, maxLength, tensionLimit float64) (int, error)；ApplyOffset(index int, delta Vec2) error；Step() StepReport；NodePosition(index int) (Vec2, bool)；LinkStatus(index int) (LinkStatus, bool)；Chains() [][]int；Stats() RopeStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 单步迭代次数、节点规模、段规模非正时按 1 生效，节点规模最少为 2；段张力上限配置为 0 表示不设段上限。
2. 节点质量为非正值时返回 ErrInvalidConfig；超过节点规模返回 ErrNodeBudget；节点序号按加入顺序从 0 开始。
3. 段的两端必须是不同且存在的节点，否则返回 ErrInvalidLink；同一对节点重复成段返回 ErrLinkExists；段长或张力阈值非正返回 ErrInvalidLink；超过段规模返回 ErrLinkBudget。
4. 段张力阈值超过配置的段上限时返回 ErrTensionLimit；固定节点不接受外力位移，ApplyOffset 对其返回 ErrNodePinned，非法序号返回 ErrInvalidNode。
5. 单步按配置的迭代次数逐轮处理未断裂的段，段按序号升序；每轮先算段当前长度，超长时把超出量沿段方向按两端质量倒数分摊，固定端不动。
6. 一段在一轮内被修正后，张力按该次超出量累加；累计张力超过该段阈值时该段立即断裂，断裂段不再参与后续迭代。
7. 断裂只影响该段，链条拆成两段并各自保留当前位置；其余段不得一起断开，断开后的两侧各自继续求解；已断段两端不再互相约束，分量划分要立即反映到后续查询。
8. 迭代预算耗尽时保留当前已应用的修正，不额外补偿也不回退到步初位置；下一步从当前坐标继续。
9. 同一节点被相邻两段同时拉动时，修正按段序号依次叠加并按各自质量倒数分摊，不做平均截断。
10. Chains 返回全部节点按未断裂段连通后的分量，按最小节点序号升序排列，分量内节点序号升序；断裂后落单的节点也单独成段。
11. 步报告返回步号、修正次数、本次断裂段列表、当前分量数与剩余超长总量；统计返回节点数、段数、断裂段数与步数。
12. 快照必须保留节点坐标、固定标记、段参数、累计张力、断裂标记与步数；恢复后继续 Step 时不得复活已断段，也不得把累计张力清零。

硬约束：一步内的段修正整体提交，出现非法中间状态时回退到步初坐标（原子）；段按序号升序处理，同一节点的修正按段顺序累加（顺序）；单步迭代次数、节点与段规模、段张力上限都必须失败关闭（上限/预算）；同一初始坐标与同一配置在固定步数后必须得到相同坐标（确定性）。

请交回单段超长在一步内的修正结果、一处段断裂前后的分量划分，以及迭代预算耗尽时的剩余超长总量。

## 运行方式

```bash
go test ./...
```
