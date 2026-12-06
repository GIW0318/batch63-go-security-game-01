# batch63-go-safety-auth-18

模块路径：`gsb/batch63-go-safety-auth-18`
包名：`task`
实现文件：`paos_exchange_registry.go`
用例目录：`tests/`

## 题面

增强代理在转发反向 SOAP 请求时，把回执消费地址换成了另一个同样可达的地址，交换仍然成立；同一交换被两个读取器登记为回执消费者，后一个覆盖了前一个；断言消费者地址只差一个查询参数也被当成同一地址放行。根因是 PAOS 头中的回执消费地址与断言消费者地址没有分别登记，也没有核对两者归属同一请求方。需要在模块 `gsb/batch63-go-safety-auth-18` 的文件 `paos_exchange_registry.go` 中实现包名 `task`、核心类型 `PaosExchangeRegistry` 的反向 SOAP 交换登记。

公开接口：NewPaosExchangeRegistry(cfg PaosConfig) *PaosExchangeRegistry；Config() PaosConfig；SetNow(now time.Time)；RegisterRequester(reg PaosRegistration) error；BeginExchange(exchangeID string, header PaosHeader) (PaosExchange, error)；BindConsumer(exchangeID, consumerID, receiptURL string) error；Dispatch(exchangeID string) error；ConsumeReceipt(exchangeID, consumerID string, receipt []byte) (Consumption, error)；LookupExchange(exchangeID string) (PaosExchange, bool)；Stats() PaosStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. RegisterRequester 要求请求方标识、断言消费者地址、回执消费地址都非空，否则 ErrInvalidRequest；同一请求方重复登记完全相同的三元组视为成功。
2. 同一请求方再次登记但任一地址不同返回 ErrRequesterExists，并保留首次登记；后续 BeginExchange 只按首次登记核对。
3. BeginExchange 要求交换标识与请求方标识非空，否则 ErrInvalidRequest；请求方未登记返回 ErrRequesterNotFound；交换标识重复返回 ErrExchangeExists。
4. PAOS 头中的断言消费者地址与回执消费地址都必须与登记值逐字符相等，路径、末尾斜杠与查询都不得改写；任一不等返回 ErrAddressMismatch 且不创建交换。
5. 新交换处于 negotiated 阶段且没有消费者；活动交换数受 MaxExchanges 约束，超过返回 ErrExchangeBudget；已完成交换不占活动名额。
6. BindConsumer 要求交换存在，消费者标识与回执地址非空，回执地址与交换记录的回执消费地址精确一致，否则 ErrAddressMismatch；交换不存在返回 ErrExchangeNotFound。
7. 一次交换只能绑定一个回执消费者；第二次绑定（无论消费者标识是否相同）返回 ErrConsumerExists，首个消费者与阶段保持不变。
8. Dispatch 只允许在 consumer-bound 阶段调用，成功后阶段变为 soap-sent；其他阶段返回 ErrExchangeStage；重复调用同样返回 ErrExchangeStage。
9. ConsumeReceipt 只允许在 soap-sent 阶段调用，消费者标识必须与已绑定消费者一致，否则 ErrConsumerNotFound；回执原始字节为空返回 ErrInvalidRequest。
10. 消费成功生成含交换标识、消费者标识、回执摘要与消费时刻的消费记录，阶段变为 completed；消费时刻取模块时钟。
11. Stats 返回请求方数、交换总数、活动数、完成数与被拒绝操作数；地址不符、第二个消费者与阶段不符都计入拒绝数。
12. 快照必须保留请求方登记、计数器、交换阶段、已绑定消费者与消费记录；恢复后的阶段与消费者不得回退或丢失，已完成的交换不得重新进入转发。Restore 不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有内容不变；Config 返回构造时的上限。

还有三处容易做错的地方需要自行把握：PAOS 头缺失时不得按普通浏览器流程继续；回执消费地址与断言消费者地址相同不构成合法，仍须各自登记；交换完成后的迟到回执必须丢弃，不能再次消费。

硬约束：一次交换只能绑定一个回执消费者，并发绑定只能有一个成功，其余必须看到 ErrConsumerExists（并发/原子）；交换阶段、消费者与消费记录必须随快照往返，恢复后不得回退阶段（快照/恢复）；活动交换按上限失败关闭，完成交换不占名额（上限/预算）；地址比较只按登记值逐字符进行，相同输入在任何调用顺序下结论一致（确定性）。

请交回替换回执消费地址后的拒绝结论、两个消费者同时登记时的胜出者，以及快照恢复后各交换所处的阶段。

## 运行方式

```bash
go test ./...
```
