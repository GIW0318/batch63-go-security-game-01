# batch63-go-game-dev-07

模块路径：`gsb/batch63-go-game-dev-07`
包名：`task`
实现文件：`salvage_yield_arbiter.go`
用例目录：`tests/`

## 题面

一次整组拆解在清单里夹着锁定装备时仍移除了其余装备，材料也写进了背包；同一件装备在清单里出现两遍时被移除两次并重复产出；产出材料会占满背包空位时，装备先消失、材料只写进一半。背包里出现了既无法解释来源、也无法恢复的差额。需要在模块 gsb/batch63-go-game-dev-07 的文件 salvage_yield_arbiter.go 中实现包名 task、核心类型 SalvageYieldArbiter 的拆解结算：按类别与品质查产出表、整组校验、一次性移除并写入材料。

公开接口：NewSalvageYieldArbiter(cfg SalvageConfig) *SalvageYieldArbiter；Config() SalvageConfig；AddRecipe(category, quality string, yields []MaterialYield) error；Recipe(category, quality string) ([]MaterialYield, bool)；AddEquipment(itemID, category, quality string, locked, bound bool) error；Equipment(itemID string) (EquipmentItem, bool)；EquipmentCount() int；MaterialCount(materialID string) int；BackpackUsed() int；FreeSlots() int；OfferSalvage(requestID string, itemIDs []string) (SalvageResult, error)；Result(requestID string) (SalvageResult, bool)；Stats() SalvageStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 产出表按类别与品质登记；类别、品质、材料标识非空，产出数量为正，否则返回 ErrInvalidRequest；重复登记返回 ErrRecipeExists；未登记的组合在整组校验阶段返回 ErrRecipeNotFound。
2. 装备标识、类别、品质非空才能入包；重复标识返回 ErrItemExists；入包前按当前占用与 SlotCapacity 判断，放不下返回 ErrBackpackFull。
3. OfferSalvage 要求请求号非空、清单非空，否则返回 ErrInvalidRequest；清单长度超过 MaxGroupSize 返回 ErrGroupBudget，整组保持原样。
4. 清单逐项校验：装备不存在返回 ErrItemNotFound；锁定装备返回 ErrItemLocked；已绑定装备即使未锁定也返回 ErrItemBound；任一校验失败时整组不移除、不产出、不记录结果。
5. 整组校验通过后才一次性移除全部候选并写入材料；产出按材料标识汇总，同一材料在多件装备上重复出现只写一条累计数量。
6. 同一件装备在清单中重复出现时，只按首次出现校验并只移除一次，重复位置不重复计数、不重复产出。
7. 产出材料的条目数超过 MaxYieldEntries 返回 ErrYieldBudget，整组保持原样；条目数按不同材料标识计。
8. 背包占用由装备件数与不同材料条目数合计；整组拆解后的占用必须同时考虑移除装备释放的空位与新出现材料占用的空位，放不下时整组拒绝，不能先移除装备再报失败。
9. 同一请求号只结算一次，重复提交返回首次结果且不再移除任何装备、不再写入材料；Result 只返回已结算请求，未知请求返回 false。
10. Stats 汇总装备件数、材料条目数、占用槽数、已结算请求数与已拆解件数；FreeSlots 等于 SlotCapacity 减去 BackpackUsed，BackpackUsed 不会为负。
11. 快照保留产出表、背包中的装备与材料、已结算请求；恢复后 Result、占用与统计必须延续，下一次拆解按恢复后的背包判断空位。
12. Restore 拒绝空载荷与无法识别的载荷，返回 ErrBadSnapshot 且现有背包、产出表与已结算请求都不变；Config 返回构造时的上限。

硬约束：整组拆解要么全部装备移除并产出全部材料，要么清单、背包与已结算请求都不变（原子）；同一请求号只结算一次，同组内按清单顺序校验与产出，汇总顺序确定（幂等/顺序）；单组件数、单次产出材料条目数与背包占用都受上限约束，超限必须失败关闭（上限/预算）。

请交回整组失败前后的背包占用与清单对照、同一请求号重放后的材料份数，以及产出表未登记时整组是否保留的结论。随包可见用例必须全部通过，不允许改写用例、跳过或按固定输入写死；只使用标准库在本地实现。

## 运行方式

```bash
go test ./...
```
