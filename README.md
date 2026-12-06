# batch63-go-game-render-09

模块路径：`gsb/batch63-go-game-render-09`
包名：`task`
实现文件：`stencil_bit_allocator.go`
用例目录：`tests/`

## 题面

模板缓冲的位平面在多个效果之间出现了互相踩踏：一个效果申请的位段被另一个效果从中间切开复用，结果模板比较读到混合掩码；帧末回收时，持久效果也被一并清掉，下一帧重新申请又落到了不同的起始位，画面边缘出现闪烁。还有同优先级的两个效果争抢同一段时，后申请者按编号把先申请者顶掉，导致先申请者本帧完全失效；同一段位平面在相邻帧之间还会被重复编排，模板比较结果随帧号抖动。需要在模块 `gsb/batch63-go-game-render-09` 的文件 `stencil_bit_allocator.go` 中实现包名 `task`、核心类型 `StencilBitAllocator` 的位平面编排：连续段查找、优先级抢占、帧末回收与持久保留。

公开接口：NewStencilBitAllocator(cfg StencilConfig) *StencilBitAllocator；ValidateStencilConfig(cfg StencilConfig) error；Config() StencilConfig；Reserve(req EffectRequest) (EffectSegment, error)；Release(effectID string) error；Segment(effectID string) (EffectSegment, bool)；Segments() []EffectSegment；BeginFrame(frame int) error；EndFrame() (ReclaimResult, error)；Stats() AllocatorStats；Reset() error；Snapshot() ([]byte, error)；Restore([]byte) error。

需要落地的行为：
1. 位平面总宽必须为正且不超过掩码可表示的位数；非法配置返回 ErrInvalidConfig。
2. 预留要求效果标识非空、位宽非负且不超过总宽；同一效果重复预留返回 ErrEffectExists。
3. 位宽为零的请求是合法空操作，不占用位平面，也不改变优先级次序。
4. 预留优先选择起点最小的连续空闲段，段长恰好等于请求位宽；不得把两段不相邻的空闲位拼成一段。
5. 没有足够连续空闲段时，只抢占优先级严格更低且标记为可抢占的效果；同优先级不互相抢占，不可抢占的效果无论优先级多低都不被抢占。
6. 抢占在同一原子步骤内完成：要么完整拿到连续位平面，要么占用表保持原样，不出现半段占用或部分效果已失效。
7. 被抢占效果的掩码与恢复值一并失效，重新预留时从空闲段重新编排，不沿用旧段。
8. 持久效果在帧末不回收，但仍可被优先级更高且可抢占的请求抢占。
9. 帧号必须严格递增；帧末回收所有非持久效果并返回回收与保留的效果标识，持久效果保留其原段。
10. 同一优先级先到者保留，后到者失败且不改动占用表；失败预留计入拒绝计数。
11. 快照必须保留占用表、效果段、持久标记与帧号；恢复后帧号从原值继续递增，且不重复编排同一段，损坏的载荷返回 ErrBadSnapshot 且现有内容不变。
12. 并发预留不得让两个效果拿到重叠位段；成功预留的总位宽不得超过总宽；Reset 清空占用表、帧号与统计但保留总宽。

硬约束：一次预留要么完整拿到连续位平面，要么保持占用表不变，不出现半段占用（并发/原子）；位平面总宽固定，单效果位宽不得超过剩余连续段，同优先级不互相抢占（上限/预算）；占用表、效果段与持久标记进入快照，恢复后不重复编排同一段（快照/恢复）。

请交回连续段查找结果、被抢占效果清单与帧末回收前后的占用表。

## 运行方式

```bash
go test ./...
```
