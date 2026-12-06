# batch63-go-safety-vuln-07

模块路径：`gsb/batch63-go-safety-vuln-07`
包名：`task`
实现文件：`gomod_replace_arbiter.go`
用例目录：`tests/`

## 题面

依赖解析器在处理替换与排除指令时出现了三种错位：一条把目标写成标准库路径的替换仍然生效，定型后的图里出现了来历不明的模块；同一模块被声明了两次替换，历史里只剩最后一次，无法追溯；某个替换版本低于该模块记录的安全下限，解析器却照常采用了较低版本。范围是 gsb/batch63-go-safety-vuln-07 的 gomod_replace_arbiter.go，核心类型 GomodReplaceArbiter 负责收集需求、替换、排除与安全下限，在校验通过后一次性定型需求图。

公开接口：NewGomodReplaceArbiter(cfg ArbiterConfig) *GomodReplaceArbiter；Config() ArbiterConfig；AddRequirement(module, version string) error；AddReplacement(module, target, version string) error；AddExclusion(module, version string) error；SetSecurityFloor(module, version string) error；Build() (GraphResult, error)；Lookup(module string) (GraphNode, bool)；ReplacementHistory(module string) []ReplaceRecord；CompareVersions(left, right string) (int, error)；Stats() ArbiterStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 模块路径与目标都不得为空；版本必须是 v 加三段数字，格式错误返回 ErrVersionMalformed，空模块或空目标返回 ErrInvalidRequest。
2. 需求按模块与版本去重，重复登记视为成功且不重复计数；同一模块可以有多个候选版本，定型时选其中最高的未被排除版本。
3. 替换目标只有两种合法形式：以 ./ 或 ../ 开头的相对路径，或首段带点的模块路径；相对路径不得出现两个及以上前导 ..，否则返回 ErrPathEscape，段数超过 MaxPathDepth 返回 ErrPathDepth。
4. 目标首段不带点又不以 ./ 或 ../ 开头时判定为标准库路径，定型阶段返回 ErrStdlibTarget，图不得定型；模块路径目标必须匹配 AllowedPrefixes 中的前缀，否则返回 ErrTargetNotAllowed。
5. 路径形式的替换不得携带版本；带版本的替换参与安全下限比较，替换版本低于该模块的安全下限返回 ErrBelowSecurityFloor，原需求版本保持不变。
6. 同一模块的多条替换按声明顺序生效，后者覆盖前者；历史保留全部记录，只有最后一条 Active 为真，序号必须递增。
7. 排除按模块与版本命中并去重，重复登记视为成功；被排除的版本不参与选择，某模块的全部候选版本都被排除时返回 ErrExcludedVersion；结果里的 Excluded 记录被排除的候选版本数。
8. 定型时模块数超过 MaxNodes 返回 ErrNodeBudget；替换指令数超过 MaxReplacements 在登记阶段返回 ErrReplaceBudget。
9. 定型要么整体成功要么完全不动：校验失败时上一次成功的图必须原样保留，Lookup 仍返回旧节点，失败计数加一，成功定型让 Builds 加一。
10. GraphResult.Modules 按模块路径字典序排列；路径替换的节点版本沿用需求版本，模块替换的节点版本取替换版本；同一组指令重复定型必须得到相同结果。
11. 快照保存需求、替换历史与生效标记、排除、安全下限与上一次定型的图；恢复后查询与重新定型的结果一致；空载荷或无法识别的载荷返回 ErrBadSnapshot 且状态不变。

另外三处边界需要自行判断：工作区整体移动后相对路径替换是否仍然有效；同一模块的替换与排除同时命中时如何裁决；安全下限恰好等于替换目标版本时应判通过还是拒绝。

硬约束：替换生效与图重新定型在同一步完成；替换按声明顺序应用，且不得丢失被覆盖的记录；替换指令数、图节点数与路径深度全部封顶；同一组指令在并发定型下必须得到相同图。

请交回替换目标指向标准库路径时的错误与图是否定型、替换版本低于下限后原需求版本的取值，以及同一模块两次替换的历史顺序与生效标记。

## 运行方式

```bash
go test ./...
```
