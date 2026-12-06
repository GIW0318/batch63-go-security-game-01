# batch63-go-safety-net-12

模块路径：`gsb/batch63-go-safety-net-12`
包名：`task`
实现文件：`urpf_next_hop_guard.go`
用例目录：`tests/`

## 题面

边界路由器在等价多路径链路切换后，大量本应放行的入站报文被丢弃，而一些从错误接口进入的报文反而被放行；同一源前缀在严格与松散之间来回抖动，转发表整体替换时还出现了新旧代际混用。范围是 gsb/batch63-go-safety-net-12 的 urpf_next_hop_guard.go，包名 task，核心类型 UrpfNextHopGuard，负责反向下一跳查询、严格与松散模式判定、源前缀观测与转发表代际快照，用于削弱源地址伪造攻击并支撑反向路径防护。

公开接口：NewUrpfNextHopGuard(cfg UrpfConfig) *UrpfNextHopGuard；Config() UrpfConfig；LoadGeneration(generation int, entries []PrefixEntry) error；Generation() int；SnapshotInfo() ForwardingSnapshot；NextHops(prefix string) ([]NextHop, bool)；Check(sourcePrefix, inInterface string) (CheckResult, error)；SourceMode(sourcePrefix string) (SourceModeInfo, bool)；ForgetSource(sourcePrefix string) error；Stats() UrpfStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 转发表代际必须为正且严格大于当前代际，否则返回 ErrGenerationStale；前缀为空返回 ErrInvalidRequest，同一代内前缀重复返回 ErrDuplicatePrefix，下一跳接口为空同样返回 ErrInvalidRequest。
2. 每代前缀数与每个前缀的下一跳数受上限约束，非正上限表示不限制；超限返回 ErrPrefixLimit 或 ErrNextHopLimit，失败的一代不得部分生效；偏离窗口或恢复窗口小于 1 返回 ErrInvalidConfig。
3. Check 按最长前缀匹配查询当前代际的只读快照，没有任何反向路由时视为丢弃并累计丢弃计数，且不改变该源前缀的偏离与对齐状态。
4. 严格模式要求反向下一跳集合中存在出接口等于入接口的下一跳才放行；集合中该接口是否为首选不影响判定。
5. 严格模式丢弃时累计该源前缀的连续偏离，达到窗口阈值后转入松散模式并清空偏离；结果中的模式字段表示本次判定使用的模式，而不是迁移后的模式。
6. 松散模式只要求存在反向路由，不要求出接口相等；放行时若入接口命中集合中的任一下一跳则累计对齐，连续对齐达到恢复窗口后回到严格模式；未命中则把对齐清零。
7. 默认前缀参与松散模式的判定，与普通前缀使用同一规则；没有反向路由时松散模式同样丢弃并累计丢弃计数。
8. 每个源前缀独立保存模式、偏离与对齐；首次出现按严格模式登记；转发表整体替换不重置任何源前缀的状态。
9. ForgetSource 清除一个源前缀的观测状态，未知前缀返回 ErrSourceNotFound；清除后再次出现按严格模式重新登记。
10. 每次 Check 必须绑定单一快照代际，结果中的代际字段必须等于判定所用快照；代际切换与查询不得混用新旧前缀集合。
11. Stats 返回累计代际数、当前前缀数、两种模式的放行数、丢弃数与模式迁移数；快照保留当前代际、全部前缀与下一跳、各源前缀的模式与计数，恢复后 Generation 与 SourceMode 必须一致。

硬约束：代际切换与查询快照绑定必须在同一临界区完成，旧代际只读（并发/原子）；代际号只能单调递增且不得回退复用（顺序）；每一代的前缀数与下一跳数封顶，失败的加载不得改变当前代际或统计（上限/预算）。

请交回一次严格到松散的迁移记录、一次恢复到严格所需的连续对齐次数，以及转发表替换后仍可查询到的下一跳集合。

## 运行方式

```bash
go test ./...
```
