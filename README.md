# batch63-go-safety-vuln-09

模块路径：`gsb/batch63-go-safety-vuln-09`
包名：`task`
实现文件：`svg_active_content_guard.go`
用例目录：`tests/`

## 题面

内容协作站点允许作者上传矢量插图，同一份插图在预览、导出和远端渲染三处给出了不同结论：预览里图标的位置被事件处理属性改写，导出文件里又出现已经删掉的脚本节点，远端渲染还把样式里的外部地址当成图片请求发了出去。需要在模块 gsb/batch63-go-safety-vuln-09 的文件 svg_active_content_guard.go 中实现包名 task、核心类型 SvgActiveContentGuard 的活动内容清洗组件，按命名空间判定元素与属性，只保留表现层内容。

公开接口：NewSvgActiveContentGuard(cfg SvgGuardConfig) *SvgActiveContentGuard；Config() SvgGuardConfig；ResolveNamespace(prefix, defaultNS string) (string, bool)；ElementAllowed(namespace, local string) bool；AttributeAllowed(namespace, local string) bool；Sanitize(nodes []*SvgNode) ([]*SvgNode, SvgSanitizeReport, error)；Parse(data []byte) ([]*SvgNode, error)；Serialize(nodes []*SvgNode) ([]byte, error)；SanitizeDocument(data []byte) ([]byte, SvgSanitizeReport, error)；Stats() SvgGuardStats；ResetStats()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 元素与属性先解析命名空间再匹配白名单；未知命名空间的元素整体移除，不按本地名放行。
2. 同一本地名在不同命名空间下分别判定，不合并成一条白名单记录；命名空间为空或为 SVG 的属性按表现属性处理。
3. 脚本元素、外部对象容器与其它不在白名单内的元素连同子树移除，子树内每个元素都计入移除数。
4. 本地名以 on 开头的属性一律移除，不论其命名空间与所在元素是否保留。
5. 链接属性只保留以 # 开头的同文档片段引用，带协议或指向脚本的链接连同属性移除。
6. style 属性与 style 元素文本逐段清洗，含表达式或非片段 url 的声明被剥离，其余声明保留并计数。
7. 样式剥离后为空或超过 MaxStyleLength 时移除该样式；属性数、元素总数或嵌套深度超限时整份文档拒绝。
8. 超限返回 ErrLimitExceeded 且不产出部分结果；空载荷、无法识别的载荷与缺少本地名的节点返回 ErrBadDocument。
9. 清洗后导出并再次读入，二次判定不得再发现可移除内容；仍有残留时以 ErrRecheckFailed 拒绝整份文档。
10. 报告给出移除元素数、移除属性数、剥离样式数、被拒元素数与是否拒绝；被拒元素只统计白名单或命名空间判定移除的元素。
11. 统计累计文档数、移除元素数、移除属性数、剥离样式数与拒绝次数；ResetStats 清零统计但保留配置。
12. 并发清洗不得修改输入节点树，每次调用都按输入内容完整计数且不丢统计；快照保留配置与统计，恢复拒绝损坏载荷并保持原状态。

硬约束：移除元素与其全部属性引用必须在同一步完成，不能留下只删了一半的节点或悬空引用（原子性）；命名空间解析必须先于白名单匹配，未知命名空间不能退化成按本地名判定（顺序）；元素数、属性数、嵌套深度与样式长度都必须封顶，超限即拒绝整份文档（上限/预算）。

验收：交回一份含脚本、事件属性、外部链接与超长样式的插图在清洗前后的节点数、属性数与报告计数，说明二次读入后为什么没有残留；随附检查全部通过是前提，改检查或按固定输入写死都不接受；并发清洗与快照往返请自行回归，代码只允许使用标准库。

## 运行方式

```bash
go test ./...
```
