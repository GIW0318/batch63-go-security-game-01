# batch63-go-safety-net-05

模块路径：`gsb/batch63-go-safety-net-05`
包名：`task`
实现文件：`svcb_binding_selector.go`
用例目录：`tests/`

## 题面

服务绑定记录的选择策略在三个场景不一致：同一优先级下有多个目标时，选择结果随遍历次数变化；记录携带未知必选键时仍被用来生成连接参数；别名目标继续指向别名时，解析既不检测环也不限制跳数。需要在模块 `gsb/batch63-go-safety-net-05` 的文件 `svcb_binding_selector.go` 中实现包名 `task`、核心类型 `SvcbBindingSelector` 的记录选择：加载记录集、按优先级分组、核验必选键、解析别名链、生成连接参数。

公开接口：NewSvcbBindingSelector(cfg SelectorConfig) *SvcbBindingSelector；Config() SelectorConfig；Load(name string, records []ServiceBinding) error；Unload(name string) error；Records(name string) ([]ServiceBinding, bool)；Names() []string；Select(name string) (Selection, error)；ResolveAlias(name string) (string, error)；Stats() SelectorStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. Load 要求服务名非空、记录集非空；优先级为负、目标名为空或参数键为空的记录返回 ErrInvalidRecord。
2. 同一服务名重复 Load 以新记录集整体替换旧记录集，不保留旧记录；Unload 删除记录集，未知服务名返回 ErrNoRecords。
3. Select 按优先级数值从小到大分组尝试，数值越小优先级越高；同一优先级组内按登记顺序选择第一个可用记录。
4. 记录的参数键重复出现时该条记录不可用，不按最后一个值覆盖；参数顺序必须按登记顺序原样返回。
5. mandatory 参数列出的键必须全部在 KnownKeys 中；未知必选键使整条记录不可用，不得忽略该键继续生成连接参数。
6. 同优先级组内没有可用记录时进入下一优先级组；所有组都没有可用记录返回 ErrNoUsableRecord；分组与组内顺序只由记录集本身决定，不依赖调用次数或遍历方式。
7. 别名记录必须继续解析其目标名，并按相同规则选择目标名的记录；最终选择携带 ViaAlias 与 Hops。
8. 别名链必须按防护要求检测环并限制 MaxAliasHops；成环返回 ErrAliasCycle，超过跳数返回 ErrAliasHopLimit，且不得产生目标。
9. 目标名为单点根名时表示服务不可用，返回 ErrServiceUnavailable，不得改用地址记录或其他优先级组。
10. 别名记录不得携带连接参数；携带参数的别名记录整条不可用；单点根名与不可用记录都不能进入最终选择。
11. 快照必须保留全部服务名、记录集与统计；恢复后 Select 的结果必须与恢复前一致，统计与记录集也必须与快照时刻一致；Restore 遇到空载荷、非法 JSON 或非法记录返回 ErrBadSnapshot 且现有内容不变。
12. Stats 返回当前记录数、选择次数、别名跳步总数与被拒绝记录数；Config 返回构造时的已知键与跳数上限。

硬约束：同一服务名的并发 Select 必须原子，统计计数不得丢失，返回的参数切片必须是副本（并发/原子）；优先级分组与同组登记顺序必须稳定，同一输入在任何调用顺序下得到同一目标（确定性）；必选键核验、重复键拒绝与别名参数检查必须在选择前完成，不可用记录不得产生连接参数（顺序/失败关闭）；别名链跳步数受上限约束，达到上限必须失败关闭（上限/预算）。

请交回同优先级多目标的选择结果、别名链的跳步与最终目标，以及包含未知必选键的记录对最终参数的影响。

## 运行方式

```bash
go test ./...
```
