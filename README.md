# batch63-go-game-dev-01

模块路径：`gsb/batch63-go-game-dev-01`
包名：`task`
实现文件：`summon_slot_arbiter.go`
用例目录：`tests/`

## 题面

战斗区域里的召唤在最近几个版本出现了三种异常：召唤位已经用完时再次召唤，最早在场的召唤物被挤掉；主人离开战斗区域后，召唤物仍按满额存活期继续递减，回到区域时已经找不到可复原的对象；被驱散的召唤物还占着召唤位，直到存活期结束才释放。需要在模块 gsb/batch63-go-game-dev-01 的文件 summon_slot_arbiter.go 中实现包名 task、核心类型 SummonSlotArbiter 的召唤位裁决，负责召唤位占用、存活期递减、离场挂起、复原与驱散回收。

公开接口：NewSummonSlotArbiter(cfg SummonConfig) (*SummonSlotArbiter, error)；Config() SummonConfig；SetFrame(frame int)；Frame() int；Summon(req SummonRequest) (SummonContract, error)；SummonBatch(reqs []SummonRequest) ([]SummonOutcome, error)；Advance(frames int) ([]SummonEvent, error)；LeaveArea(summonerID string) (int, error)；ReturnToArea(summonerID string) (int, error)；Dismiss(summonID string) error；Lookup(summonID string) (SummonContract, bool)；Active(summonerID string) []SummonContract；Stats() SummonStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 召唤位预算与单次存活期上限必须为正，复原窗口不得为负；配置不合法时构造返回 ErrInvalidConfig，Config 返回生效配置。
2. 召唤请求号、召唤者标识、召唤物标识都不得为空，请求存活期不得为负；存活期为零时取上限，超过上限按上限计，并记录召唤时的帧号。
3. 每次召唤占用编号最小的空召唤位，同时在同一步开启存活期；任一步不成立则召唤位与存活期都不改变；没有空位返回 ErrNoSlot，既有契约全部保持原样。
4. 同一请求号只裁决一次，重复提交返回该契约的当前状态且不额外占用召唤位；同一召唤物标识在在场或挂起时再次提交返回既有契约，不占新位；已回收或已驱散的标识再次使用返回 ErrSummonRetired。
5. SummonBatch 按请求号升序逐条裁决，结果也按请求号升序返回；批内出现重复请求号、重复召唤物标识或空批时整批拒绝，返回 ErrInvalidRequest 且不改变任何状态。
6. Advance 逐帧推进且不接受负帧；每帧先让在场契约的存活期减一，归零即回收并释放召唤位，同时产生该帧的回收记录；同帧多条回收记录按召唤位升序排列。
7. 主人离场与存活期归零发生在同一帧时，先结算存活期归零回收，再结算离场挂起；已经回收的契约不进入挂起。
8. LeaveArea 把该召唤者全部在场契约转入挂起并记录挂起帧，没有在场契约返回零；重复离场同样返回零，不改变已挂起契约的挂起帧。
9. 存活期只在在场状态递减；挂起契约的剩余存活期保持不变，改为累计挂起帧数；ReturnToArea 只复原挂起帧数未超过复原窗口的契约，剩余存活期从挂起时的值继续。
10. Dismiss 只对在场或挂起契约生效，转为驱散；驱散立即释放召唤位，不等存活期结束；未知召唤物返回 ErrSummonNotFound，已回收或已驱散的再次驱散返回 ErrSummonNotActive。
11. Lookup 返回单个契约的当前状态、剩余存活期与召唤位；Active 按召唤位升序返回某召唤者的在场契约；Stats 汇总在场数、挂起数、空闲召唤位、回收数与驱散数。
12. Snapshot 导出配置、当前帧、召唤位占用、请求号记录与全部计数；Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot，失败时保持现有状态不变。

硬约束：召唤位占用与存活期开启必须原子完成，没有空位时不得挤掉既有召唤物；同一请求号与同一召唤物标识都必须幂等；同帧多个请求按请求号升序裁决，回收记录按召唤位升序输出；召唤位预算、存活期上限与复原窗口都是硬上限，同一输入在任意调用顺序下必须得到同一结论。

请交回召唤位占满时的拒绝结果、离场挂起前后的存活期对照，以及跨过复原窗口后空闲召唤位的数量。

## 运行方式

```bash
go test ./...
```
