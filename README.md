# batch63-go-game-render-05

模块路径：`gsb/batch63-go-game-render-05`
包名：`task`
实现文件：`translucent_shadow_accumulator.go`
用例目录：`tests/`

## 题面

树影落在地面上出现整块发黑，两片半透明叶片的透射率被相加成一倍多；不透明叶片经过后，同一光源下仍能看到后面的亮斑；同一接收面提交的遮挡片越多，结果越依赖提交先后；阴影边缘还会出现一圈不属于任何一个遮挡片的灰带。范围是 gsb/batch63-go-game-render-05 的 translucent_shadow_accumulator.go，核心类型 TranslucentShadowAccumulator，负责光源与接收面登记、遮挡片提交、通道透射率累积、不透明短路与每帧预算截取。

公开接口：NewTranslucentShadowAccumulator(cfg ShadowConfig) *TranslucentShadowAccumulator；Config() ShadowConfig；RegisterLight(lightID string) error；RegisterReceiver(receiverID string) error；Submit(occ Occluder) error；Flush() (FlushReport, error)；Result(receiverID, lightID string) (Transmission, bool)；Results(receiverID string) []Transmission；BeginFrame()；Stats() ShadowStats；Snapshot() ([]byte, error)；Restore(data []byte) error；Reset()。

需要落地的行为：
1. 光源与接收面标识非空且唯一，重复登记分别返回 ErrDuplicateLight 与 ErrDuplicateReceiver。
2. 遮挡片编号非空，接收面与光源必须已登记，距离有限且非负，三个通道的透射率都落在零到一之间，否则 ErrInvalidRequest 或对应的未登记错误；校验失败时不消耗接收面的名额。
3. 同一接收面同一光源下，半透明遮挡片的三通道按通道相乘累积，不做相加；通道之间相互独立，不能把三个通道的值混在一起。
4. 不透明遮挡片把该光源的透射率直接归零并短路该光源后续遮挡片；同一接收面的其他光源不受影响。
5. 同一组遮挡片无论提交顺序如何，累积出的三通道透射率完全相同；Flush 可重复调用且结果不变，重复提交与重复刷新都不会让乘积多算一次。
6. 每个接收面每帧可接收的遮挡片数量受 MaxOccludersPerReceiver 限制，超出按距离升序、距离相同按遮挡片编号升序稳定选取，其余名额舍弃。
7. 透射率为一的遮挡片不改变结果，但仍占用该接收面的遮挡片名额。
8. 同一遮挡片编号重复提交只计一次，重复提交不额外占用名额。
9. BeginFrame 清空本帧待处理遮挡片并推进帧号，flush 后每个已登记光源都有一条从一出发的结果；已封存结果在新帧开始后仍可查询，直到下一次 flush 覆盖。
10. Result 只返回已登记接收面与已登记光源的组合；Results 按光源标识升序返回该接收面的全部结果。
11. Snapshot 包含光源表、接收面表、已提交遮挡片、已封存结果与帧号；Restore 后同一遮挡片不重复计入，帧号从原值继续递增。
12. Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot；Reset 清空全部登记与结果。

硬约束：同一组遮挡片无论提交顺序如何都必须得到逐通道相同的透射率，截取只依赖距离与编号，不依赖内部遍历顺序（确定性/顺序）；光源表、接收面表、待处理遮挡片与已封存结果必须随快照往返，恢复后同一遮挡片不重复计入（快照/恢复）；每个接收面每帧的遮挡片数量受预算约束，超出部分只减少名额、不改变已选中的乘积（上限/预算）。

请交回两片滤片相乘后的三通道数值、预算截取前后的接收面结果，以及帧切换后的遮挡片计数。

## 运行方式

```bash
go test ./...
```
