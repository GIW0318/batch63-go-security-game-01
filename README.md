# batch63-go-safety-other-01

模块路径：`gsb/batch63-go-safety-other-01`
包名：`task`
实现文件：`pseudonym_salt_guard.go`
用例目录：`tests/`

## 题面

同一名玩家在分析侧的两个数据域里被记录成同一个人，合并统计后就能把两个域的行为拼回一条完整画像；另一侧，一次盐代际替换之后，新写入的假名仍带着旧代际的编号，旧编号却已经无法回查，导致同一主体在系统里出现两条互不相关的记录。需要在模块 gsb/batch63-go-safety-other-01 的文件 pseudonym_salt_guard.go 中实现包名 task、核心类型 PseudonymSaltGuard 的主体假名组件，用主体、数据域与盐代际做确定性变换，保证同域可关联、跨域不可关联，并让轮换期间的读写有明确归属。

公开接口：NewPseudonymSaltGuard(cfg PseudonymConfig) *PseudonymSaltGuard；Config() PseudonymConfig；CreateDataset(dataset string) error；RotateSalt(dataset string) (int, error)；RetireGeneration(dataset string, generation int) error；GenerationState(dataset string) (SaltGeneration, error)；Resolve(dataset, subject string) (PseudonymMapping, error)；ResolveBoth(dataset, subject string) (PseudonymMapping, PseudonymMapping, error)；Lookup(dataset, pseudonym string) (PseudonymMapping, bool)；ResolveBatch(batch PseudonymBatch) (BatchResult, error)；Stats() PseudonymStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 数据域标识与主体标识都必须非空；重复注册的数据域返回 ErrDatasetExists，未知数据域的操作返回 ErrDatasetNotFound。
2. 假名由主体标识、数据域与当前盐代际确定性变换得到；同一数据域、同一代际、同一主体重复解析必须得到同一假名，不重复占用映射名额。
3. 同一主体在不同数据域必须得到不可关联的不同假名；假名中不得出现原始主体标识的子串，持久化状态也不得保存原始主体标识。
4. 每个数据域初始只有一个编号为 1 的盐代际；跨代际的假名必须不同，生成新代际时先做碰撞检测，命中已存在的假名返回 ErrCollision 且不写入。
5. RotateSalt 把当前代际加一并进入双代际状态，返回新代际号；新代际号超过 MaxSaltGenerations 时返回 ErrGenerationLimit 且保持原状态。
6. 双代际期间按主体解析只在新代际创建或返回假名；旧代际的假名仍可通过按假名查询读到，且保持未退役。
7. ResolveBoth 只在双代际状态下工作，返回旧代际与新代际的映射对，缺失的一侧按需创建；单代际状态返回 ErrNoPreviousGeneration。
8. RetireGeneration 只能退役双代际状态下可读的旧代际；退役后该代际全部映射标记为已退役，状态回到单代际，退役当前代际或未知代际返回 ErrInvalidRequest。
9. 每个数据域的映射总数受 MaxMappingsPerDataset 限制，达到上限返回 ErrMappingLimit 且不写入；同一主体的重复解析不受影响。
10. 一次解析的主体条目数超过 MaxBatchSize 时整组拒绝并返回 ErrBatchTooLarge；空主体条目计入拒绝数，重复主体只生成一条映射并计入重复数。
11. 统计给出数据域数、映射总数、已退役映射数与累计代际数；已退役映射仍保留在存储中参与碰撞检测。
12. 并发解析同一主体只能产生一条映射并返回同一假名；快照保留数据域、代际、映射对与统计，恢复拒绝空载荷或损坏载荷并保持原状态。

硬约束：假名生成与碰撞检测必须在同一步完成，不能先写入再检查（原子性）；盐代际、双代际映射对与退役标记必须随快照往返，恢复后不得重新激活已退役代际（快照/恢复）；每个数据域的映射数、盐代际数与一次生成量都必须封顶，超限失败关闭且不留下半条映射（上限/预算）。

验收：交回同一主体在两个数据域的假名差异、一次盐轮换前后的代际与可读映射，以及达到映射上限时的拒绝计数；随附检查要全绿，不许改检查，也不许按固定输入写死；代码只允许使用标准库，并发解析与快照往返请自行回归。

## 运行方式

```bash
go test ./...
```
