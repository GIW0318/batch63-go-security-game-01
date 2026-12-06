# batch63-go-safety-net-07

模块路径：`gsb/batch63-go-safety-net-07`
包名：`task`
实现文件：`vxlan_endpoint_admission.go`
用例目录：`tests/`

## 题面

两个虚拟网络标识共用同一台宿主后，原本互相隔离的租户开始收到对方的内层报文：一端把同一源地址同时登记在多个虚拟网络标识下，封装后的报文只按源地址命中，落进了错误的虚拟网络；未登记的源端点发出的报文被当作默认网络接收；端点条目被撤销并重新登记后，携带旧代际编号的报文仍能通过。需要在模块 `gsb/batch63-go-safety-net-07` 的文件 `vxlan_endpoint_admission.go` 中实现包名 `task`、核心类型 `VxlanEndpointAdmission` 的隧道端点准入：端点登记、源地址登记、条目撤销、报文准入、丢弃统计与快照恢复。

公开接口：NewVxlanEndpointAdmission(cfg VxlanConfig) *VxlanEndpointAdmission；Config() VxlanConfig；RegisterEndpoint(endpointAddr string, vni int) (VxlanEntry, error)；AllowSource(endpointAddr string, vni int, sourceAddr string) error；RevokeEndpoint(endpointAddr string, vni int) (int, error)；RemoveEndpoint(endpointAddr string, vni int) error；LookupEndpoint(endpointAddr string, vni int) (VxlanEntry, bool)；AdmitPacket(pkt VxlanPacket) (VxlanDecision, error)；Stats() VxlanStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 端点地址必须非空，虚拟网络标识必须为正整数，任一项不合法返回 ErrInvalidRequest；同一端点地址与同一标识只登记一次，重复登记返回 ErrEndpointExists。
2. 新条目的代际从 1 开始；同一端点地址在不同虚拟网络标识下是两条互不相干的条目，各自维护代际与源地址集合。
3. 源地址必须非空，并且只能登记到已存在的条目；未知条目返回 ErrEndpointUnknown，重复登记同一源地址视为成功且不重复计数。
4. 报文要求端点地址与源地址非空、虚拟网络标识为正整数，不合法返回 ErrInvalidRequest，不进入任何虚拟网络。
5. 报文只在源端点、源地址与虚拟网络标识三者同时命中同一条目时准入；源端点与标识未登记返回 ErrEndpointUnknown，源地址不在该条目集合返回 ErrSourceNotAllowed。封装外层地址变化而内层源地址不变时，仍按报文声明的源端点判定。
6. 每个条目只认自己的源地址集合；同一源地址登记在多个虚拟网络标识下时，必须按报文携带的标识选择对应条目，不能合并成一个集合。
7. 报文的代际编号必须等于条目的当前代际，过期代际返回 ErrStaleGeneration，并且不进入虚拟网络。
8. RevokeEndpoint 把条目代际加一并返回新代际，条目与源地址集合保留；旧代际报文此后一律被丢弃。
9. RemoveEndpoint 移除条目并记住其代际，再次登记同一端点与标识时从记住的代际加一开始，新条目不带任何源地址，旧代际报文仍被丢弃。
10. 每个虚拟网络标识下的条目数受 MaxEntriesPerVNI 限制，每个条目的源地址数受 MaxSourcesPerEntry 限制，越界分别返回 ErrEntryBudget 与 ErrSourceBudget。
11. 未知虚拟网络标识不得按默认网络处理，也不得因此借用其他标识下的条目或源地址。
12. Stats 返回条目数、源地址总数、准入报文数、丢弃报文数与撤销次数；快照必须保留条目代际、源地址集合与计数，恢复后旧代际报文仍被丢弃，重新登记不得把代际退回 1。

硬约束：同一端点与标识的并发登记只能成功一次，并发准入按报文条数原子计数（并发/原子）；条目代际、源地址集合与丢弃计数必须随快照往返，恢复后旧代际报文仍被丢弃（快照/恢复）；条目数与源地址数分别受上限约束，达到上限必须失败关闭（上限/预算）；同一报文在同一状态下必须得到同一结论，不得因登记顺序改变已登记条目的判定（确定性）。

请交回：同一源地址登记在两个虚拟网络标识下的准入结论、条目撤销与重新登记后的代际结果，以及快照恢复后旧代际报文的丢弃计数。

## 运行方式

```bash
go test ./...
```
