# batch63-go-game-render-04

模块路径：`gsb/batch63-go-game-render-04`
包名：`task`
实现文件：`toon_band_evaluator.go`
用例目录：`tests/`

## 题面

同一套卡通材质在清晨与正午之间出现一条生硬的色带边界，阈值附近的受光面整体跳了一档；末段边缘光被加到所有色阶上，暗部也发白；替换色阶表后旧样本仍然返回缓存颜色；同一件时装在两个时段之间切换时，颜色分布也对不上。范围是 gsb/batch63-go-game-render-04 的 toon_band_evaluator.go，核心类型 ToonBandEvaluator，负责材质登记、阈值表校验、光照强度合成、色阶查找、软过渡混合与边缘光叠加。

公开接口：NewToonBandEvaluator(cfg ToonConfig) *ToonBandEvaluator；Config() ToonConfig；RegisterMaterial(spec MaterialSpec) error；SetBandTable(materialID string, table BandTable) error；Table(materialID string) (BandTable, bool)；Evaluate(req ShadeRequest) (BandResult, error)；EvaluateFrame(reqs []ShadeRequest) (FrameReport, error)；Result(materialID, sampleID string) (BandResult, bool)；Stats() ToonStats；Snapshot() ([]byte, error)；Restore(data []byte) error；Reset()。

需要落地的行为：
1. 材质标识非空且唯一，重复登记返回 ErrMaterialExists；色阶表必须通过校验后才能登记，校验失败时材质不落库，也不占用标识。
2. 阈值表严格递增、每个阈值落在零到一之间；相邻阈值间距必须大于两倍过渡宽度，否则 ErrInvalidTable；校验按登记顺序全表检查，任一项不满足即整体拒绝。
3. 色阶强度数量必须等于阈值数量加一，全部有限且非负；过渡宽度与末段边缘光强度非负。
4. 合成光照按七成漫反射加三成半球环境计算，两项都必须落在零到一之间，否则 ErrInvalidRequest。
5. 强度恰好等于阈值时归入较高色阶；过渡宽度为零时在该阈值硬切。
6. 阈值表少于两个阈值时，所有强度都归入首段且不产生相邻混合。
7. 强度落在某个阈值上下过渡宽度内时，与相邻色阶按千分数定点比例混合；阈值以上的归属切换后仍保留向低一档的混合份额。
8. 边缘光只按视线与法线夹角在末段叠加，不改变色阶索引，也不参与软过渡混合。
9. 同一材质、同一强度与同一张表必须得到相同的色阶、混合比例与最终强度；不同材质的表互不影响；求值不读取外部时钟、随机源或全局状态。
10. SetBandTable 接受新表后，该材质已求值的结果立即失效，再查询返回不存在，下一次求值按新表计算，旧表不得继续参与后续求值。
11. 单帧求值最多处理 MaxSamplesPerFrame 个样本，预算按样本条数计数，重复样本也各占一条；超出的样本保留上一次结果并把 Updated 置为假；该值非正表示不限制。
12. Snapshot 包含材质表、已求值结果与帧计数；Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot。

硬约束：同一材质、同一光照强度与同一张表必须产生相同的色阶与混合比例，所有求值只依赖登记表与请求参数（确定性/顺序）；阈值表、过渡宽度与已求值条目必须随快照往返，恢复后从下一条目继续（快照/恢复）；单帧求值的样本数受预算约束，超出部分不覆盖已有结果也不推进缓存，预算内完成的求值立即写回缓存（上限/预算）。

请交回阈值下方过渡区的色阶与混合千分数、换表前后的查询结论，以及单帧预算耗尽时的求值计数。

## 运行方式

```bash
go test ./...
```
