# batch63-go-game-dev-19

模块路径：`gsb/batch63-go-game-dev-19`
包名：`task`
实现文件：`branch_map_arbiter.go`
用例目录：`tests/`

## 题面

替换地图后，同一层的两个候选节点被连续选中，路径里同时写进了两条记录；幕门还没跨过，下一幕的节点已经能被选走；走进死路之后，剩余候选还在继续结算；跨幕前后的层号也没有归零，新一幕从上一幕的层号继续选择。范围是模块 gsb/batch63-go-game-dev-19 的文件 branch_map_arbiter.go，包名 task，核心类型 BranchMapArbiter。

公开接口：NewBranchMapArbiter(cfg MapConfig) *BranchMapArbiter；Config() MapConfig；AddNode(nodeID string, act, layer int) error；AddEdge(fromID, toID string) error；MarkGate(nodeID string) error；Start() (RunStatus, error)；Choose(requestID, nodeID string) (ChoiceResult, error)；CrossGate(requestID string) (GateResult, error)；Available() []string；Status() RunStatus；Path() []string；Stats() MapStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 幕数、每层候选规模、单局选择总数非正时按 1 生效；节点标识为空或幕号越界返回 ErrInvalidRequest，重复节点标识返回 ErrNodeExists，同层候选超限返回 ErrLayerBudget。
2. 出边只能从当前节点指向同幕下一层；幕门节点只能指向下一幕第 0 层；其他形状返回 ErrInvalidEdge，重复出边返回 ErrEdgeExists。
3. 幕门标记只对已存在节点生效，重复标记返回 ErrGateExists；已被标为幕门的节点若已有同幕出边，标记失败并返回 ErrInvalidGate。
4. Start 要求尚未开始且第一幕第 0 层至少有一个节点，否则返回 ErrNoStart；重复开始返回 ErrAlreadyStarted。
5. 选择只能命中 Available 中的节点；未开始返回 ErrNotStarted，已结束返回 ErrRunEnded，节点已关闭返回 ErrNodeClosed，其余不可选返回 ErrNotAvailable，失败时路径与当前层不变，同一请求号重复提交也不得重复关闭候选。
6. 一次成功选择同时写入路径并关闭同幕同层的其余候选；关闭与写入必须同时生效，失败不得留下半关闭状态。
7. 同一请求号的成功结果被记忆，重复提交返回首次结果且不重复计入选择总数；请求号为空返回 ErrInvalidRequest。
8. 选择非幕门节点后，Available 只包含该节点同幕下一层且未关闭的节点；没有可用出边时本局结束。
9. 选择幕门节点后 Available 为空，必须用 CrossGate 跨幕；不在幕门节点时跨幕返回 ErrNotAtGate 且停留当前幕，跨幕请求号为空同样返回 ErrInvalidRequest。
10. 跨幕成功后幕号加一、层号归零、当前节点清空，Available 变为新一幕第 0 层候选；跨过最后一幕的幕门时本局结束。
11. 本局结束条件优先于剩余可选节点；结束后的 Available 为空，任何选择都返回 ErrRunEnded，路径不再增长。
12. 快照必须保留节点与出边、幕门标记、已关闭节点、路径、请求号结果与结束标记；恢复后继续选择时已关闭节点不得重新可选，幕号与层号也必须从原值继续，恢复后的请求号记忆同样保留。

硬约束：选择与关闭同层兄弟节点必须同一步生效，失败则路径位置不变（原子）；选择只允许沿当前节点出边，同层重复请求按请求号返回首次结果（幂等/顺序）；每层候选规模、幕数与单局选择总数都必须失败关闭（上限/预算）；同一请求号在并发提交下只能产生一条路径记录（并发）。

请交回同层候选被关闭后的可用节点列表、跨幕前后的幕号与层号，以及死路结束时的路径长度。

## 运行方式

```bash
go test ./...
```
