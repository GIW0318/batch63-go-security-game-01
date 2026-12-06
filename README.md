# batch63-go-safety-vuln-02

模块路径：`gsb/batch63-go-safety-vuln-02`
包名：`task`
实现文件：`yaml_alias_budget_guard.go`
用例目录：`tests/`

## 题面

同一份带锚点与别名的文档展开后多出两个节点，引用计数和节点预算对不上；锚点被重定义之后，后面的别名仍然拿到旧内容；合并键把显式键覆盖掉了；展开中途发现超出预算时，调用方还能拿到一部分已经实例化的结果。范围是 gsb/batch63-go-safety-vuln-02 的 yaml_alias_budget_guard.go，包名 task，核心类型 YamlAliasBudgetGuard，负责文档登记、锚点代际、别名展开预算与合并键作用域。

公开接口：NewYamlAliasBudgetGuard(cfg YamlConfig) *YamlAliasBudgetGuard；Config() YamlConfig；Load(docID string, root Node) error；Drop(docID string) error；Documents() []string；LookupAnchor(docID, anchor string) (AnchorInfo, bool)；Validate(docID string) error；Expand(docID string) (Expanded, error)；Reset(docID string) error；Stats() YamlStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 文档标识与锚点名必须非空；文档标识重复返回 ErrDocumentExists，未加载的文档返回 ErrDocumentUnknown，Documents 按标识升序返回；根节点只接受映射、序列与标量，别名不能作为根；锚点只在所属文档内可见，不跨文档共享。
2. 节点形状在 Load 时校验：别名节点的目标锚点名非空；映射节点的键非空；序列节点只包含子节点；违反返回 ErrInvalidRequest 且不登记文档。
3. 别名只能引用在先序位置上更早定义的锚点；引用尚未定义或更晚定义的锚点返回 ErrAliasUndefined，文档保持未展开状态。
4. 锚点重定义按代际递增：后续别名解析使用最新代际的定义，已经展开完成的实例保持旧代际内容；LookupAnchor 返回当前代际、定义位置与该代际已被引用的次数。
5. 每次别名实例化在同一步扣减节点预算并累加该锚点的引用次数，合并来源里的别名继续展开时同样计数；引用次数超过 MaxAliasRefs 返回 ErrAliasBudget。
6. 展开节点总数超过 MaxExpandedNodes 时立即拒绝整份文档并返回 ErrExpansionBudget，不返回部分结果，已实例化节点不保留，文档回到未展开状态。
7. 展开后的路径深度超过 MaxDepth 返回 ErrDepthBudget；深度的计算包含别名内部继续展开的部分。
8. 合并键只接受映射节点或指向映射的别名；指向标量或序列返回 ErrMergeNotMapping；合并键本身不出现在展开结果中。
9. 合并时显式键优先于合并来源；多个合并来源按出现顺序，先出现者优先；同一映射内重复的显式键返回 ErrDuplicateKey，展开结果记录合并次数。
10. 展开结果的键顺序：显式键保持原始顺序，合并补入的键按来源顺序追加在后面；序列保持原有顺序。
11. 同一文档重复 Expand 返回内容相同的展开结果并复用已完成的展开，不重复扣减预算；Reset 清除展开状态，允许重新展开并按新的引用重新计数。
12. Validate 只做别名顺序与合并键类型校验，不扣预算也不展开；Stats 统计文档数、锚点数、展开成功数、拒绝数与累计展开节点数；Snapshot 与 Restore 保留文档、锚点代际、展开状态、计数与上限配置，Restore 对空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：别名计数扣减与节点实例化必须在同一步完成，预算耗尽时不得留下半个展开结果（并发/原子）；别名只能引用此前定义且未被后续重定义覆盖的锚点，合并键按显式优先、来源先后的顺序处理（顺序）；展开节点总数、嵌套深度与每锚点引用次数全部封顶（上限/预算）；同一文档在同一状态下重复展开必须得到同一节点序列（确定性）。

请交回重定义前后别名取到的锚点代际、预算耗尽时的文档状态，以及合并键与显式键冲突后的键顺序。

## 运行方式

```bash
go test ./...
```
