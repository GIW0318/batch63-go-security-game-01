# batch63-go-game-dev-20

模块路径：`gsb/batch63-go-game-dev-20`
包名：`task`
实现文件：`pet_gene_breeder.go`
用例目录：`tests/`

## 题面

两只宠物配种后，子代毛色一会随父本一会随母本，同一请求重复提交却出生了两只；近亲配对没有退化标记，冷却还从配对那一刻起算。范围是模块 gsb/batch63-go-game-dev-20 的文件 pet_gene_breeder.go，包名 task，核心类型 PetGeneBreeder。

公开接口：NewPetGeneBreeder(cfg GeneConfig) *PetGeneBreeder；Config() GeneConfig；SetFrame(frame uint64)；RegisterPet(petID string, loci []LocusPair) error；Phenotype(petID string) (map[string]string, error)；Pet(petID string) (PetInfo, bool)；Kinship(firstID, secondID string) (float64, error)；CanPair(firstID, secondID string) error；Pair(requestID, firstID, secondID string) (Gestation, error)；Deliver(requestID string) (Birth, error)；Gestation(requestID string) (Gestation, bool)；Stats() BreedStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 单只繁育次数上限与同时孕育上限非正时按 1 生效，亲缘阈值负值按 0 生效；帧号只能由 SetFrame 推进，所有时间判断都以当前帧为准。
2. 宠物标识必须非空且唯一，重复登记返回 ErrPetExists；每个基因位必须给出两个等位，等位为单个字母且同一基因位内必须是同一个字母的大小写形式，否则返回 ErrInvalidGenes，登记失败不留下宠物。
3. 表现型由显性等位决定：同一基因位内出现大写等位时表现型取大写，两个都是小写时表现隐性性状；Phenotype 返回每个基因位实际表现的等位。
4. 亲缘系数只按最近共同祖先的代数之和计算：双方到最近共同祖先的层数之和为 d 时系数为 2 的负 d 次方；没有共同祖先为 0，同一个体为 1，表现型相同不影响系数。
5. 繁育前要求双方都存在且不是同一个体，双方已用繁育次数都未达上限、都过了冷却、且孕育数未达上限；任一不满足按对应错误返回，且不扣任何一方次数。
6. 一次配对同时占用双方各一次繁育次数并创建一个孕育记录，任一方次数不足则双方都不扣；同一请求号重复配对返回首次孕育记录，不重复扣次数。
7. 子代在每个基因位分别从父本与母本各取一个等位，选取由请求号与基因位派生的确定性序列决定；相同请求号与相同亲本必须得到相同组合。
8. 即使父母在同一基因位上的等位对完全相同，子代仍按派生结果抽取，而不是把父母的等位对原样复制。
9. 出生必须等到当前帧到达孕育记录的出生帧，提前出生返回 ErrNotDue 且状态不变；出生一步同时写入子代、推进双方冷却与释放孕育名额。
10. 同一请求号最多产出一只子代，重复出生返回首次结果；子代标识由请求号确定，重复请求不得写入第二只宠物。
11. 亲缘系数超过阈值时子代带退化标记并使用延长后的冷却；未超过阈值使用基础冷却。冷却从子代出生帧起算，而不是从配对帧起算。
12. 快照必须保留宠物、亲本关系、繁育次数、冷却、退化标记、孕育记录与已出生结果；恢复后继续出生同一请求号必须得到同一子代，不得重复占用繁育次数。

硬约束：配对同时扣双方次数并占用孕育名额，任一方不足则整体不生效（原子）；同一请求号只产出一只子代，等位抽取对同一请求号确定（幂等/确定性）；繁育次数、亲缘阈值与同时孕育数都必须失败关闭（上限/预算）；出生帧与冷却都以逻辑帧号判断，不依赖真实时间（帧序）。

请交回同一请求号两次配对的繁育次数、一次近亲配对子代的退化标记与冷却值，以及父母等位对完全相同时子代的等位组合。

## 运行方式

```bash
go test ./...
```
