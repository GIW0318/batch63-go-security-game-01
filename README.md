# batch63-go-game-dev-09

模块路径：`gsb/batch63-go-game-dev-09`
包名：`task`
实现文件：`item_family_fusion.go`
用例目录：`tests/`

## 题面

同族升阶合成在件数不足时仍然扣掉了部分参与件；参与件里混入锁定件时，其余件被移除，产出却已经写进背包；同一请求号在产出后重放，又扣了一次参与件并多出一件产出；产出还曾经因为发起者背包已满而消失，参与件却已不见。需要在模块 gsb/batch63-go-game-dev-09 的文件 item_family_fusion.go 中实现包名 task、核心类型 ItemFamilyFusion 的同族升阶：按固定件数门槛把同族同阶物品合成一件高一阶物品，一次性移除全部参与件并写入产出。

公开接口：NewItemFamilyFusion(cfg FusionConfig) *ItemFamilyFusion；Config() FusionConfig；SetRecipe(familyID string, fromStage, need int) error；Recipe(familyID string, fromStage int) (FusionRecipe, bool)；AddItem(itemID, familyID string, stage int, ownerID string, locked bool) error；Item(itemID string) (FusionItem, bool)；OwnedItems(ownerID string) []FusionItem；BagUsed(ownerID string) int；SubmitFusion(req FusionRequest) (FusionResult, error)；ResolveFrame(frame int, reqs []FusionRequest) (FrameOutcome, error)；Result(requestID string) (FusionResult, bool)；Stats() FusionStats；Frame() int；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 配方按族与来源阶登记；族标识非空，来源阶为正，目标阶不超过 MaxStage，件数门槛在 2 到 MaxParticipants 之间；非法门槛返回 ErrParticipantCount，目标阶越界返回 ErrStageBudget，重复配方返回 ErrRecipeExists。
2. 物品入包要求物品、族、归属非空，阶为正且不超过 MaxStage；重复标识返回 ErrItemExists；归属者背包已满返回 ErrBagFull。
3. SubmitFusion 要求请求号、族、发起者非空，来源阶为正；配方不存在返回 ErrRecipeNotFound；参与件数不等于门槛返回 ErrParticipantCount，清单内有重复标识返回 ErrInvalidRequest。
4. 每个参与件必须存在、族与阶匹配；不存在返回 ErrItemNotFound，族或阶不符返回 ErrParticipantMismatch。
5. 参与件中含锁定件时整次合成拒绝，不移除任何件、不产出、不记录结果。
6. 全部参与件校验通过后才一次性移除并写入一件高一阶产出，产出使用新的唯一标识，归属为发起者，产出写入后不可拆回参与件。
7. 产出入包前按发起者背包计算净占用：移除其名下参与件释放空位、再加入一件产出；放不下返回 ErrBagFull，整次回滚且不留半成品。
8. 同一请求号只产出一次，产出后重放返回首次产出且不再扣件、不再写背包；Result 只返回已产出请求。
9. ResolveFrame 在同一帧内按请求号升序逐次校验与结算，前一个请求移除的参与件对后一个请求不可见；被拒请求记入拒绝清单，已成功请求不回滚。
10. 帧只能向前，倒退返回 ErrInvalidFrame 且状态不变；空的请求清单合法，只推进帧。
11. Stats 汇总物品数、配方数、成功合成数、请求数、当前帧；OwnedItems 与 BagUsed 按归属统计，产出计入发起者。
12. 快照保留配方、物品、产出请求与帧；恢复后 Result、占用与帧延续，恢复拒绝空载荷与无法识别的载荷，返回 ErrBadSnapshot 且现有内容不变。

硬约束：合成要么移除全部参与件并写入产出，要么清单与背包都不变（原子）；同一请求号只产出一次，同帧多个合成按请求号升序逐次校验（幂等/顺序）；单次参与件数、目标阶数与归属者背包占用都受上限约束（上限/预算）。

请交回件数不足与锁定件两种拒绝下的参与件保留清单、同一请求号重放后的产出份数，以及同帧两个请求争用同一组参与件时的先后结论。

## 运行方式

```bash
go test ./...
```
