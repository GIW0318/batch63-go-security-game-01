# batch63-go-safety-net-04

模块路径：`gsb/batch63-go-safety-net-04`
包名：`task`
实现文件：`h2_header_block_assembler.go`
用例目录：`tests/`

## 题面

同一连接上的头块跨帧装配在边界上反复出错，承载请求的会话状态被错误推进：续帧之间插入另一流的头帧后，原流没有重置而是把两个流的负载拼进了同一段头块；续帧数量与累计字节已经超过预算，装配器仍然继续接收；首帧已经带结束标记时又收到同流续帧，窗口被重新打开。需要在模块 `gsb/batch63-go-safety-net-04` 的文件 `h2_header_block_assembler.go` 中实现包名 `task`、核心类型 `H2HeaderBlockAssembler` 的头块装配：开启窗口、累加续帧、结束判定、预算控制与流重置。

公开接口：NewH2HeaderBlockAssembler(cfg AssemblerConfig) *H2HeaderBlockAssembler；Config() AssemblerConfig；AcceptFrame(frame HeaderFrame) (BlockResult, error)；ActiveStream() (uint32, bool)；StreamState(streamID uint32) (StreamStatus, bool)；CompletedBlock(streamID uint32) ([]byte, bool)；ResetStream(streamID uint32) error；ConnectionBytes() int；Stats() AssemblerStats；Snapshot() ([]byte, error)；Restore(data []byte) error；Close() error。

需要落地的行为：
1. 流标识为 0 或负载为空返回 ErrInvalidFrame；窗口关闭后所有帧返回 ErrAssemblerClosed。
2. 空闲时首个头帧开启该流的装配窗口并返回未完成结果；窗口内只接受同一流的续帧，未完成的窗口只允许由该流自己的续帧推进。
3. 续帧之间出现其他流的头帧时，当前流被重置并返回 ErrStreamInterleaved，插入帧不得被接入。
4. 首帧负载超过 MaxFrameBytes 返回 ErrFrameTooLarge 且不开启窗口；非正上限表示不设该级上限。
5. 累计头块字节超过 MaxBlockBytes 或续帧数量超过 MaxContinuations 时返回 ErrBudgetExceeded 并重置该流；续帧数量不含首帧；连接级 MaxConnectionBytes 与流级预算同时计算，任一级超限都必须按失败关闭策略终止。
6. 首帧带结束标记时该流立即完成并保存完整头块，结束标记在整段头块中只能出现一次，此后同流续帧必须被拒绝，不得重新开启窗口。
7. 已完成的流再次收到帧返回 ErrStreamComplete；已完成头块可通过 CompletedBlock 取出，取出的是副本。
8. StreamState 对活动、已完成或已重置的流返回对应字节数、帧数、完成与重置标记；未知流返回 false。
9. ResetStream 可将活动或已完成的流标记为重置并丢弃其负载；重复重置同一流视为成功，未知流返回 ErrStreamNotFound；被重置流上的迟到续帧必须丢弃，不能重新开启窗口。
10. Close 重置活动窗口并关闭装配器；重复 Close 视为成功；连接级累计字节通过 ConnectionBytes 返回。
11. 快照必须保留活动窗口的流标识、已累计负载、帧数与预算计数；恢复时校验活动窗口与流槽位一致，不一致按非法载荷处理；恢复后继续接入剩余续帧应得到与未中断时相同的头块；Restore 遇到空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。
12. Stats 返回已接入帧数、完成头块数、重置次数与累计字节数；Config 返回构造时的四级上限。

硬约束：同一流的并发帧必须原子接入，累计字节、帧数与连接计数不得丢失或重复（并发/原子）；窗口只能服务一个流，任何交错都必须重置当前流（顺序/互斥）；头块字节与续帧数量同时受上限约束，超限必须失败关闭并丢弃半成品（上限/预算）；首帧带结束标记后不得再接受续帧，被重置流上的迟到续帧必须丢弃（顺序/确定性）。

请交回交错帧后的流状态、预算耗尽时的半成品处置，以及快照恢复后继续装配得到的头块长度。

## 运行方式

```bash
go test ./...
```
