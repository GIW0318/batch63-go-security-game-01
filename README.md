# batch63-go-safety-vuln-04

模块路径：`gsb/batch63-go-safety-vuln-04`
包名：`task`
实现文件：`template_include_jail.go`
用例目录：`tests/`

## 题面

模板渲染服务在加载局部模板时出现了三类异常：一条相对路径的包含指令把渲染器带到了根目录之外，渲染结果混入了不该出现的内容；同一个局部模板被两个字面路径引用后，片段被展开了两次，页面出现重复区块；还有人把包含链改成互相引用，渲染进程在同一个文件上来回打转，整次渲染被拖垮。范围是 gsb/batch63-go-safety-vuln-04 的 template_include_jail.go，核心类型 TemplateIncludeJail 负责维护包含根集合、以文件身份为准的包含图，以及单次展开的深度与数量边界。

公开接口：NewTemplateIncludeJail(cfg IncludeJailConfig) *TemplateIncludeJail；Config() IncludeJailConfig；AddRoot(rootPath string) error；AddDir(path string, device, inode int) error；AddFile(path string, device, inode int, body string) error；AddSymlink(path, target string) error；Resolve(includePath, fromTemplate string) (ResolvedInclude, error)；Expand(templatePath string) (IncludeGraph, error)；Node(id FileIdentity) (IncludeNode, bool)；Stats() IncludeJailStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 目录、文件和符号链接都以规范化的绝对路径登记，根目录 / 本身也要先登记为节点；重复登记返回 ErrNodeExists，父目录缺失返回 ErrNodeNotFound，路径不规范返回 ErrInvalidRequest。
2. 根集合只接受已登记的目录；同一路径重复登记返回 ErrRootExists，新根超过 MaxRoots 返回 ErrRootBudget，非正上限表示不限制。
3. 包含指令的目标必须是非空相对路径；绝对路径直接返回 ErrPathNotRelative，空目标返回 ErrInvalidRequest，两种情况都不得读取目标文件。
4. 相对路径以包含者所在目录为基准拼接后逐段解析：路径段缺失返回 ErrNodeNotFound，中途经过普通文件返回 ErrNotRegular，符号链接跳数超过 MaxSymlinkHops 返回 ErrSymlinkLoop。
5. 每一段符号链接都必须先展开，再判断最终文件身份是否落在某个已登记根的子树内且设备号与根一致；越界返回 ErrOutsideRoot，判定顺序不得颠倒。
6. 包含图以文件身份去重：同一身份在一次展开中只展开一次，之后遇到的同一身份只让 Deduped 加一，不再读取正文；两个字面路径指向同一身份时也按同一节点处理。
7. 环按身份判定：目标身份仍在当前展开栈上时返回 ErrIncludeCycle 并交回零值包含图，不得暴露部分节点；每次被拒绝的指令都让 Rejected 加一。
8. 根模板深度为 0，直接包含为 1；展开深度超过 MaxDepth 返回 ErrIncludeDepth，单个模板的指令数超过 MaxIncludesPerTemplate 返回 ErrIncludeBudget。
9. 只有普通文件可以被展开，目录与缺失目标分别返回 ErrNotRegular 与 ErrNodeNotFound；成功展开后 Node 按身份返回节点，节点带路径、所属根、深度与按正文顺序排列的子身份。
10. 边界核对与节点登记必须在同一临界区完成；多个调用方并发展开同一模板时，每个调用拿到的展开数与去重数必须一致，统计按调用累计且各计一次。
11. 快照保存根集合、已登记节点、计数器与最近一次成功展开的图；恢复后根仍可识别、Node 仍可查询、计数继续累加；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

还有三处边界需要自行判断：根集合内的符号链接指向同设备其他子树时如何裁定；硬链接让同一文件具有两个路径时身份如何合并；包含深度正好到达上限时再遇到环，深度与环哪个先生效。

硬约束：符号链接展开必须早于边界判定，顺序颠倒视为错误；包含节点登记与边界核对在同一临界区内原子完成；根条目数、展开深度、单模板指令数与符号链接跳数全部封顶，超限一律失败关闭；快照往返不得丢失根、节点或计数。

请交回越界包含被拒绝时的错误值与 Rejected 计数、同一文件两个字面路径的展开与去重计数，以及环出现在包含栈上时的图是否为空。

## 运行方式

```bash
go test ./...
```
