# batch63-go-game-dev-02

模块路径：`gsb/batch63-go-game-dev-02`
包名：`task`
实现文件：`shield_layer_absorber.go`
用例目录：`tests/`

## 题面

带多层护盾的目标在承受伤害后，护盾剩余量与生命值经常对不上：有时最内层被同一段伤害扣减两次，有时异型护盾按全额吃掉了伤害，还有护盾在到期的那一帧仍然参与吸收。需要在模块 gsb/batch63-go-game-dev-02 的文件 shield_layer_absorber.go 中实现包名 task、核心类型 ShieldLayerAbsorber 的分型护盾结算，负责护盾层栈、伤害类型匹配、折减吸收、穿透与生命扣减。

公开接口：NewShieldLayerAbsorber(cfg ShieldConfig) (*ShieldLayerAbsorber, error)；Config() ShieldConfig；SetFrame(frame int)；Frame() int；AddShield(req ShieldRequest) (ShieldLayer, error)；ApplyDamage(ev DamageEvent) (DamageReport, error)；ApplyFrame(events []DamageEvent) ([]DamageReport, error)；Advance(frames int) ([]ShieldLayer, error)；RemoveShield(shieldID string) error；Layers() []ShieldLayer；Health() int；Stats() ShieldStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 护盾层数上限、默认存续期与初始生命必须为正，异型折减比例必须落在零到一百之间；配置不合法时构造返回 ErrInvalidConfig，Config 返回生效配置。
2. AddShield 要求护盾标识与伤害类型非空、吸收量大于零；存续期为零时取默认值，超过默认值按默认值封顶；层的到期帧等于加入时的帧号加存续期；重复护盾标识返回 ErrShieldExists。
3. 护盾层数达到上限而仍有新层进入时，替换最早到期的未满层；所有层都已满则返回 ErrLayerBudget，层栈与生命完全不变。
4. 伤害按同型层优先、异型层次之的顺序处理；同型层内部与异型层内部都按插入顺序由内向外。同型层按剩余量全额吸收，异型层只按折减比例吸收，单层吸收量都不超过当前伤害与该层剩余量。
5. 一层吸收到零后标记耗尽，剩余伤害继续穿透到下一层；穿透不回溯任何已耗尽层，也不回落到前面跳过的同型层；全部层处理完后剩余伤害落到生命。
6. 一次伤害要么在层栈上整体完成扣减，要么任何层与生命都不变；伤害标识、伤害类型为空或伤害不为正时返回 ErrInvalidRequest，层栈与生命保持原样。
7. ApplyFrame 按伤害标识升序结算同一帧的多段伤害，各段共享同一层栈，报告顺序与结算顺序一致。
8. 护盾到期与伤害结算发生在同一帧时，先结算到期移除，再结算伤害；Advance 逐帧推进存续期且不接受负帧，到期层从任意未耗尽或已耗尽状态直接移除并出现在返回的移除列表里。
9. RemoveShield 手动移除指定层，未知标识返回 ErrShieldNotFound；Layers 按插入顺序返回层快照。
10. 报告只列出实际吸收量大于零的层，记录每层吸收量、剩余量与是否耗尽；Stats 汇总层数、各层剩余总量、生命、累计吸收、累计穿透与到期层数。
11. 生命不得为负；剩余伤害超过当前生命时，报告中的生命扣减按实际扣减计，生命停在零，后续伤害的穿透量不能再从生命里扣出负数。
12. Snapshot 保留配置、帧号、层栈顺序、各层剩余量、存续期与全部累计；Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot，失败时保持现有状态不变。

硬约束：一次伤害在层栈与生命上的扣减必须原子完成；同型层先于异型层、同类型内按插入顺序由内向外，禁止重复扣减同一层；护盾层数、单层吸收量、存续期与异型折减比例都是硬上限或硬边界；同一输入在任意调用顺序下必须得到同一份吸收报告。

请交回超量伤害穿透后的生命扣减、异型护盾的折减吸收量，以及层数达到上限时的替换结论。

## 运行方式

```bash
go test ./...
```
