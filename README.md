# batch63-go-safety-net-13

模块路径：`gsb/batch63-go-safety-net-13`
包名：`task`
实现文件：`pmtud_quote_binding_guard.go`
用例目录：`tests/`

## 题面

跨路径传输中，一条流在收到伪造的尺寸通告后把路径估计降到远低于链路真实值，随后报文长期按过小尺寸发送；另一些通告引用的报文根本不属于本机近期发出的流，却仍然改写了目的地址的估计值。范围是 gsb/batch63-go-safety-net-13 的 pmtud_quote_binding_guard.go，包名 task，核心类型 PmtudQuoteBindingGuard，负责路径估计、引用报文校验、黑洞探测与冻结，作为路径最大传输单元防护的一部分，避免通告被攻击者利用。

公开接口：NewPmtudQuoteBindingGuard(cfg PmtudConfig) *PmtudQuoteBindingGuard；Config() PmtudConfig；SetNow(now time.Time)；RegisterDestination(destination string, initialSize int) error；ForgetDestination(destination string) error；ObserveFlow(destination string, flow FlowKey, prefix []byte) error；HandleQuote(notice QuoteNotice) (QuoteResult, error)；Estimate(destination string) (EstimateInfo, bool)；StartProbe(destination string) (Probe, error)；ConfirmProbe(destination string, generation int, success bool) (EstimateInfo, error)；Stats() PmtudStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 目的地址标识必须非空，初始估计不得低于协议最小值，低于时返回 ErrInvalidRequest，重复登记返回 ErrDestinationExists；未知目的地址的查询与遗忘返回 ErrDestinationNotFound；最小估计、下调阈值或冻结时长非正返回 ErrInvalidConfig。
2. 观测流必须登记目的地址、完整流键与传输层头前缀；前缀不足 4 字节返回 ErrInsufficientPrefix；每个目的地址缓存的流键数受上限约束，超限按最旧淘汰。
3. 尺寸通告必须携带目的地址、引用流键、引用长度与传输层头前缀；引用长度或前缀不足 4 字节返回 ErrInsufficientPrefix，前缀与缓存流键的前 4 字节不一致返回 ErrPrefixMismatch，流键不在缓存返回 ErrFlowUnknown；只含端口字段的最短前缀视为充分。
4. 通告值低于协议最小值时返回 ErrQuoteBelowFloor，估计值不变；通告值不低于当前估计时不改变估计，并返回未变更结果。
5. 只有严格低于当前估计的通告才生效，估计值只降不升；同一流短时间出现多个不同通告值时，只采纳首个能再次下调的值。
6. 连续下调次数达到阈值后进入黑洞怀疑态；非下调通告把连续下调计数清零；冻结期内任何外部通告都返回 ErrFrozen，估计值保持协议最小值。
7. StartProbe 只在黑洞怀疑态可用，否则返回 ErrNotSuspect；同一目的地址的未完成探测数受上限约束，超限返回 ErrProbeLimit；每次探测的代际单调递增。
8. 探测确认成功把状态置为已确认并清零下调计数；探测确认失败把估计值回退到协议最小值、进入冻结态，冻结时长从确认时刻起算；探测确认与外部通告同时到达时，以探测确认结果为准，外部通告不得改写探测代际。
9. 确认探测必须携带与未完成探测一致的代际，代际不匹配返回 ErrProbeGeneration；找不到探测或探测已完成返回 ErrProbeNotFound。
10. 流键缓存、探测表与冻结截止时刻必须随快照保留，恢复后 Estimate 返回同样的估计值、状态、探测代际与冻结截止时刻；恢复后仍在冻结期的通告继续被拒绝。
11. 每个目的地址的估计、状态与计数互相独立；SetNow 推进时钟只影响冻结判定，不改变探测代际。

硬约束：估计下调、探测代际推进与流键淘汰必须在同一临界区提交（并发/原子）；无探测确认时估计值只允许下降，冻结期内忽略外部通告（单调/顺序）；每目的地址的流键数与未完成探测数封顶，协议最小值不可越过（上限/预算）。

请交回一次成功下调后的估计值与状态、一次探测失败后的冻结截止时刻，以及缓存淘汰后旧流键通告的拒绝结果。

## 运行方式

```bash
go test ./...
```
