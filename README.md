# batch63-go-game-dev-03

模块路径：`gsb/batch63-go-game-dev-03`
包名：`task`
实现文件：`form_shift_arbiter.go`
用例目录：`tests/`

## 题面

双形态角色在切换后频繁出现资源丢失：形态甲剩余的资源结转过去后形态乙的池子没有变化；资源不足以支付切换代价时，代价却已经被扣掉；形变期还没结束就允许再次切换，两套资源池互相污染。需要在模块 gsb/batch63-go-game-dev-03 的文件 form_shift_arbiter.go 中实现包名 task、核心类型 FormShiftArbiter 的形态切换裁决，负责两套资源池、结转与代价、形态锁定技能、形变期与被击败回收。

公开接口：NewFormShiftArbiter(cfg ShiftConfig) (*FormShiftArbiter, error)；Config() ShiftConfig；SetFrame(frame int)；Frame() int；Grant(form FormID, amount int) (int, error)；CurrentForm() FormState；Pool(form FormID) (int, bool)；RegisterSkill(req SkillRequest) error；UseSkill(skillID string) (SkillUse, error)；RequestShift(req ShiftRequest) (ShiftOutcome, error)；Advance(frames int) (FormState, error)；Defeat() (FormState, error)；Stats() FormStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 资源池上限、形变期帧数必须为正，结转比例落在零到一百之间，切换代价与单帧恢复预算不得为负；初始位于形态甲且两套资源池为空；配置不合法时构造返回 ErrInvalidConfig。
2. Grant 只接受形态甲或形态乙，增加量必须为正；资源池各自封顶在上限，返回增加后的余量；非法形态返回 ErrInvalidForm，非法数量返回 ErrInvalidRequest。
3. RegisterSkill 要求技能标识非空、代价不得为负、所属形态只能是甲或乙；重复技能标识返回 ErrSkillExists，形态非法返回 ErrInvalidForm。
4. 形态锁定技能只在所属形态可用：形态不符返回 ErrSkillLocked，资源不足返回 ErrResourceShort，两者都不扣任何资源；未知技能返回 ErrSkillNotFound。
5. UseSkill 在所属形态扣减对应资源池并返回扣减后余量，另一形态的资源池不变；技能定义、代价与所属形态不得在运行时被改写。
6. 切换请求号为空返回 ErrInvalidRequest，目标形态不属于甲或乙返回 ErrInvalidForm；目标与当前形态相同返回 ErrSameForm；形变期内一律返回 ErrMorphLocked；同一请求号只结算一次，成功与拒绝结果都按请求号记忆，重复提交返回首次裁决。
7. 切换必须原子结算：先从当前形态资源扣除切换代价，代价不足返回 ErrResourceShort 且不扣任何资源；再把剩余资源按结转比例向下取整结转到目标形态并累加，超过目标池上限的部分丢弃；当前池清零，形态切换，形变期置为配置帧数。
8. 两套资源池各自有上限，每帧按单帧恢复预算各自恢复，恢复不超过上限；资源池在切换前后与形变期内都持续恢复。
9. Advance 逐帧推进，先递减形变期再结算恢复，负帧返回 ErrInvalidFrame 且不改变状态；形变期在最后一帧结算后归零，同一帧随后到达的切换请求视为形变期已结束。
10. Defeat 只在形变期内生效：立即回到形态甲、清空形态乙资源、形变期归零，形态甲资源保留；不在形变期时返回 ErrNotMorphing，任何状态都不改变。
11. 结转余数直接丢弃，不累积到下一次切换；CurrentForm 返回当前形态、当前池余量与形变剩余帧；Pool 返回指定形态余量；Stats 汇总两池余量、形变剩余、切换次数、被拒次数与已注册技能数。
12. Snapshot 保留当前形态、两套资源池、形变剩余帧、技能定义、请求号记录、帧号与全部计数；Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot，失败时保持现有状态不变。

硬约束：切换在同一步结算代价扣除、比例结转、上限裁剪与形态标记，任一步不足则整体不生效；同一请求号只结算一次，形变期内的拒绝也按请求号固定；两套资源池各自受上限与单帧恢复预算约束；结转只由当前池余量与固定比例决定，同一输入在任何调用顺序下结果必须一致。

请交回切换前后的两池余量、资源不足时的代价扣减结果，以及形变期内再次请求切换的裁决。

## 运行方式

```bash
go test ./...
```
