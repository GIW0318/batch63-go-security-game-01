# batch63-go-game-dev-08

模块路径：`gsb/batch63-go-game-dev-08`
包名：`task`
实现文件：`temp_enchant_stripper.go`
用例目录：`tests/`

## 题面

临时附魔在到期后仍继续提供修正：到期帧已经过去，力量加成还在；同槽换上新的临时附魔后，旧附魔的修正与新附魔叠加；换装动作失败时槽位却已经被清空。更麻烦的是，同一来源重复施加时效果叠了两层，而已经消耗的触发次数在剥离后又被返还。需要在模块 gsb/batch63-go-game-dev-08 的文件 temp_enchant_stripper.go 中实现包名 task、核心类型 TempEnchantStripper 的临时附魔槽管理：按施加时确定的到期帧存续，同槽先剥离再写入，到期只回退该附魔的修正。

公开接口：NewTempEnchantStripper(cfg EnchantConfig) *TempEnchantStripper；Config() EnchantConfig；Frame() int；AddItem(itemID string, slotIDs []string) error；Item(itemID string) (ItemEnchants, bool)；Apply(req EnchantRequest) (EnchantSlot, error)；UseCharge(itemID, slotID string) error；TotalModifier(itemID, stat string) int；Slot(itemID, slotID string) (EnchantSlot, bool)；Active(itemID string) []EnchantSlot；AdvanceTo(frame int) error；Stats() EnchantStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 装备标识非空，槽位清单非空且槽位标识不重复、不为空；槽位数超过 MaxSlotsPerItem 返回 ErrSlotBudget；重复装备返回 ErrItemExists；未知装备返回 ErrItemNotFound，未知槽位返回 ErrSlotNotFound。
2. 逻辑帧从零开始，AdvanceTo 只接受不小于当前帧的目标；倒退返回 ErrInvalidFrame 且帧与槽位不变。
3. Apply 要求装备、槽位、附魔、来源标识非空，到期帧大于当前帧，触发次数为正；修正表非空，键非空且值非零，条目数超过 MaxModifiersPerEnchant 返回 ErrModifierBudget，非法输入返回 ErrInvalidRequest。
4. 空槽施加后附魔立即生效，修正计入 TotalModifier；单件装备同时存续的临时附魔数超过 MaxTempEnchantsPerItem 返回 ErrEnchantBudget 且不写入槽位。
5. 同槽已有附魔且来源与附魔都相同时，只把到期帧刷新为新值，修正与触发次数不叠加、不重置；这是同来源重复施加的处理口径。
6. 同槽已有附魔但来源或附魔不同时，先剥离旧附魔并回退它的修正，再写入新附魔；新附魔校验失败时槽位保持旧附魔、修正不变。
7. 到期帧与替换请求同帧到达时先剥离再替换，结算后只保留新附魔的修正。
8. AdvanceTo 逐帧推进并把到期帧不大于目标帧的附魔全部剥离；同一帧多个到期按到期帧与附魔标识的全序处理，剥离只回退该附魔的修正，不影响其它槽位与其它来源。
9. 剥离不返还已经消耗的触发次数，也不撤销已经产生的效果；已剥离的槽位不能再消耗触发次数。
10. UseCharge 只作用于存续中的附魔，消耗次数达到声明次数返回 ErrChargesExhausted；已用次数与累计消耗次数只增不减。
11. Stats 汇总装备数、槽位数、存续附魔、到期剥离、替换与累计消耗次数；快照保留帧、装备、槽位、修正、触发次数与计数，恢复后到期剥离要从原帧继续。
12. Restore 拒绝空载荷与无法识别的载荷，返回 ErrBadSnapshot 且现有槽位、修正与计数不变；Config 返回构造时的上限。

硬约束：同槽替换必须在一个步骤内完成旧附魔剥离与新附魔写入，任一步失败时槽位与修正都不变（原子）；同帧多个到期按到期帧与附魔标识全序剥离，结果与调用顺序无关（顺序/确定性）；单件装备的槽位数、同时存续的临时附魔数与单附魔修正条目都受上限约束（上限/预算）。

请交回到期帧与替换请求同帧时的修正合计、跨过到期帧后的槽位状态，以及同来源重复施加前后的到期帧与修正对照。随包可见用例必须全部转绿，不允许改写用例、跳过或按固定输入硬编码；只使用标准库在本地实现。

## 运行方式

```bash
go test ./...
```
