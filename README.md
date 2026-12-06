# batch63-go-game-dev-13

模块路径：`gsb/batch63-go-game-dev-13`
包名：`task`
实现文件：`round_economy_arbiter.go`
用例目录：`tests/`

## 题面

对局结算后信用点被重复扣除，购买阶段结束的同一帧里买入请求被丢掉，连败补偿把不同阵营的失败合并后一直追加，阵亡后上一回合的装备仍留在携带里，已消费的信用点又被回补一次。模块 gsb/batch63-go-game-dev-13 的文件 round_economy_arbiter.go 以包名 task 实现核心类型 RoundEconomyArbiter：每回合按上回合结果结算信用点，连败按固定梯度追加补偿且到上限即停，购买阶段内可买入与撤回本阶段买入，战斗阶段锁定购买，未撤回装备跨回合携带，阵亡时按规则丢失。

公开接口：NewRoundEconomyArbiter(cfg RoundEconomyConfig) *RoundEconomyArbiter；Config() RoundEconomyConfig；RegisterSide(side string) error；Account(side string) (SideAccount, bool)；Phase(side string) (Phase, bool)；Buy(side, requestID, itemID string, cost, slots int, frame int64) (RoundPurchase, error)；Revoke(side, requestID string) (RoundPurchase, error)；EnterCombat(side string, frame int64) error；ResolveRound(side string, won, survived bool, frame int64) (RoundSummary, error)；Carried(side string) []string；Stats() EconomyStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 阵营标识为空白时 RegisterSide 返回 ErrInvalidRequest，重复登记返回 ErrSideExists；首个回合为购买阶段，信用点为起始值，超过信用点上限的起始值按上限计。
2. 一次买入同时扣信用点与占装备位：信用点不足返回 ErrInsufficientCredits，装备位不足返回 ErrSlotsExhausted；任一项失败时两者都不变，也不产生携带条目。
3. 买入请求号相同且商品、花费、装备位一致时只结算一次并返回首次结果；请求号相同但内容不同返回 ErrRequestConflict，不重复扣费。
4. 单回合买入件数预算按未撤回的买入计数，达到上限返回 ErrBuyBudget；撤回本阶段买入后释放名额。
5. 撤回只对本回合购买阶段的买入生效：非购买阶段返回 ErrPhaseLocked，上一回合的买入返回 ErrRevokeClosed，重复撤回返回 ErrAlreadyRevoked，未知请求返回 ErrPurchaseNotFound；成功撤回返还信用点与装备位并移除一件携带。
6. EnterCombat 把阶段切到战斗并记录锁定帧；帧号倒退返回 ErrFrameOrder，重复进入返回 ErrPhase。
7. 战斗阶段拒绝锁定帧之后的买入与撤回；帧号不大于锁定帧的买入仍按购买阶段结算，即同帧先结算买入再锁定。
8. ResolveRound 只从战斗阶段结算：胜方获得胜利信用点并清零连败；败方首次失败追加基础补偿，之后每多连续失败一回合再加一个固定步长，累计不超过补偿上限。
9. 连败补偿只按本方连续失败回合数计算，不与其他阵营的失败合并；失败奖励与补偿相加后再受信用点上限约束。
10. 存活时携带装备跨回合保留；阵亡时清空携带并释放装备位，已消费的信用点不回补，也不影响下一回合的起始信用点。
11. 快照保留每个阵营的信用点、连败、回合、阶段、锁定帧、携带与购买记录；恢复后账户、阶段与统计一致，下一回合继续递增。Restore 拒绝空载荷、无法解析或阶段与锁定帧矛盾的快照，返回 ErrBadSnapshot 且现有账户不变。

硬约束：一次买入同时扣信用点与占装备位，任一不足两者都不变（原子性）；同一请求号只结算一次，撤回只对本阶段生效（幂等/顺序）；信用点上限、连败补偿上限与单回合买入件数受预算约束（上限/预算）；同帧买入先于战斗锁定结算（帧序/确定性）。

请交回战斗阶段撤回的拒绝结果、补偿到上限后的每回合追加额，以及阵亡前后携带与信用点的对照；以本地可见用例全部通过为交付口径，不得改动用例、跳过断言或按固定输入写死。

## 运行方式

```bash
go test ./...
```
