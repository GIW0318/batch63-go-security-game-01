# batch63-go-safety-sys-04

模块路径：`gsb/batch63-go-safety-sys-04`
包名：`task`
实现文件：`audit_rate_suppressor.go`
用例目录：`tests/`

## 题面

审计写入端在告警集中爆发时把磁盘写满，之后同一类事件短时间内大量涌入，日志里只剩零散记录，无法知道被压制了多少条、从哪条到哪条；另一类高严重度事件也被一起压掉。恢复写入后第一条记录直接落盘，之前被压制的区间与计数彻底丢失；进程重启后桶余量与压制计数又回到初始值。需要在模块 gsb/batch63-go-safety-sys-04 的文件 audit_rate_suppressor.go 中实现包名 task、核心类型 AuditRateSuppressor 的审计速率抑制器，负责按类别维护令牌桶、抑制策略、压制计数、恢复摘要与快照。

公开接口：NewAuditRateSuppressor(cfg AuditConfig) *AuditRateSuppressor；Config() AuditConfig；RegisterCategory(category string, highSeverity bool) error；Submit(category, payload string) (AuditResult, error)；Advance(ticks int) error；Records() []AuditRecord；Summaries() []SuppressionSummary；DrainSummaries() []SuppressionSummary；SuppressedCount(category string) (int, bool)；Tokens(category string) (int, bool)；Stats() AuditStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

故障与边界：
1. 注册类别要求类别名非空且不重复，类别数达到上限返回 ErrCategoryLimit；每类桶上限在注册时确定并初始装满，高严重度类别在注册时标明。
2. 未注册类别提交事件返回 ErrUnknownCategory，不分配输入序号、不写记录、不改变桶余量与压制计数。
3. 普通类别在桶有余量时写入一条事件记录并消耗一个令牌，输出序号严格递增；令牌查询返回当前余量。
4. 普通类别桶耗尽后，同类事件只累加压制计数并记录压制区间的起止输入序号，不写事件记录；压制计数达到上限后保持封顶不再增加。
5. 高严重度类别不参与抑制，无论桶余量如何都写入事件记录，不消耗令牌、不累加压制计数，也不推进压制区间；高严重度事件穿插不改变普通类别桶的恢复时点。
6. 推进时钟为正整数时按每拍补充量回填令牌，回填不得超过桶上限；推进为负数返回 ErrInvalidRequest，桶余量与压制计数不变。
7. 桶从耗尽恢复到有余量后，该类别首个事件必须先写一条恢复摘要，摘要包含类别、压制区间起止输入序号与压制计数，再写该事件并消耗一个令牌。
8. 摘要写入与压制计数清零在同一步完成；摘要保留条数达到上限时提交返回 ErrSummaryBacklog，计数与区间原样保留，不得只清零不写摘要。
9. 摘要可以从保留视图中取走并清空保留视图，取走不影响已写记录、当前压制计数与后续摘要；记录查询按写入顺序返回事件与摘要。
10. 快照保留每类桶余量、压制计数、压制区间、输入与输出序号、类别属性、记录与摘要；恢复后序号继续递增，压制计数不得丢失。
11. 多个写入者并发提交同一类别时按临界区串行取令牌，写入数与压制数之和等于提交数；快照恢复不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有内容不变；统计返回类别数、已写事件数、当前压制数、摘要数与保留记录数。

硬约束：摘要写入与压制计数清零在同一步完成（并发/原子）；桶余量、压制计数、压制区间与序号随快照往返（快照/恢复）；每类桶上限、压制计数与摘要保留条数同时封顶（上限/预算）。

请交回一次桶耗尽到恢复的摘要内容与压制计数、并发提交后的写入与压制总数，以及快照恢复后继续推进所得摘要的计数。

## 运行方式

```bash
go test ./...
```
