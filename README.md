# batch63-go-game-render-06

模块路径：`gsb/batch63-go-game-render-06`
包名：`task`
实现文件：`anisotropic_footprint_planner.go`
用例目录：`tests/`

## 题面

同一片地面在两个斜向相邻像素上出现了明显条带：靠近地平线的像素沿一个方向被压扁，纹理细节随距离增加没有收敛到同一级，远景与近景的过渡处还偶尔闪出一层更清晰的纹素。排查发现，足迹的长轴与短轴没有被分开处理，mip 级别只按像素中心距离取整，锥度采样数又直接沿用长短轴比，一旦比值超过各向异性上限就没有任何收敛。需要在模块 `gsb/batch63-go-game-render-06` 的文件 `anisotropic_footprint_planner.go` 中实现包名 `task`、核心类型 `AnisotropicFootprintPlanner` 的足迹规划：从相邻像素的 UV 差值构造纹理空间足迹，分解主轴，决定 mip 级别与每像素采样数，并在采样预算内完成决策封存。

公开接口：NewAnisotropicFootprintPlanner(cfg FootprintConfig) *AnisotropicFootprintPlanner；ValidateFootprintConfig(cfg FootprintConfig) error；Config() FootprintConfig；Configure(cfg FootprintConfig) error；BuildFootprint(d PixelDerivatives) (Footprint, error)；SelectMip(major, minor float64) int；SampleCount(f Footprint) int；PlanPixel(d PixelDerivatives) (FootprintDecision, error)；PlanRow(ds []PixelDerivatives) ([]FootprintDecision, error)；SetMaxSamples(n int) error；SetMaxAnisotropy(n int) error；LastDecision() (FootprintDecision, bool)；Stats() PlannerStats；Reset() error；Snapshot() ([]byte, error)；Restore([]byte) error。

需要落地的行为：
1. 纹理宽高、各向异性上限、每像素采样预算与最高 mip 级别都必须合法；非法配置返回 ErrInvalidConfig，Configure 被拒绝时原配置不变。
2. BuildFootprint 把 UV 导数按纹理宽高换算成纹素长度，再求足迹椭圆的长轴与短轴；任一导数为非有限值返回 ErrInvalidFootprint。
3. 决策的 mip 级别只由长轴长度与各向异性上限决定，并封顶到最高 mip 级别；短轴不参与 mip 选择。
4. 采样数由长短轴比向上取整得到，再被各向异性上限截断；短轴始终按单纹素覆盖处理。
5. 长短轴相等时按各向同性处理，采样数为一，且不产生锥度。
6. 长短轴比超过各向异性上限时，超出部分只用于把 mip 降得更粗，不继续增加采样数。
7. UV 差值取绝对值参与足迹构造；足迹退化为零时按 mip 零、采样数一处理，并计入退化计数。
8. 采样数超过每像素预算时，只把 mip 降一级，再按新的足迹重算采样数；长短轴比保持不变，仍超出预算则截到预算值，并标记为预算受限。
9. PlanRow 先检查整行的导数是否合法，任一项非法就整体返回 ErrInvalidFootprint，且不改动已累计的统计与上一次决策。
10. 同一足迹与同一配置无论调用多少次都得到相同的 mip 级别、采样数与锥度标记；并发规划不得让统计错乱。
11. 统计至少包含已规划像素数、累计采样数、预算下调次数与退化足迹数；LastDecision 只返回最近一次成功决策；Reset 清空统计与上一次决策但保留配置。
12. 快照必须保留配置、统计与最近一次决策；恢复后从下一像素继续累计，损坏的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：同一足迹与同一各向异性上限必须产生相同的 mip 级别与采样数，取整规则固定（确定性/顺序）；每像素采样数有硬上限，超出时按降一级 mip 处理且不改变长短轴比（上限/预算）；足迹、mip 级别与采样数进入快照，恢复后从下一像素继续（快照/恢复）。

请交回斜向足迹的长短轴、mip 与采样数三元组，以及预算受限时的下调前后对照。

## 运行方式

```bash
go test ./...
```
