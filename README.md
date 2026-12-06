# batch63-go-safety-vuln-03

模块路径：`gsb/batch63-go-safety-vuln-03`
包名：`task`
实现文件：`argv_template_sealer.go`
用例目录：`tests/`

## 题面

命令行模板替换参数后，带分号的值被拆成两段，带换行的值被截断；模板写了外壳解释前缀也没被拦住；密封后可执行文件被换成另一个文件，运行仍按旧记录放行。范围是 gsb/batch63-go-safety-vuln-03 的 argv_template_sealer.go，包名 task，核心类型 ArgvTemplateSealer，负责模板解析、参数槽绑定、参数向量密封、可执行文件身份确认与快照恢复。

公开接口：NewArgvTemplateSealer(cfg SealerConfig) *ArgvTemplateSealer；Config() SealerConfig；LoadTemplate(templateID, source string) (TemplateInfo, error)；Template(templateID string) (TemplateInfo, bool)；Templates() []TemplateInfo；Bind(templateID string, values map[string]string) (Binding, error)；LookupBinding(bindingID uint64) (Binding, bool)；Seal(bindingID uint64) (SealedVector, error)；Verify(bindingID uint64) error；Execute(bindingID uint64) (RunPlan, error)；SetExecutableIdentity(program, digest string) error；Stats() SealerStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 模板标识与源码必须非空；标识重复返回 ErrTemplateExists；源码按空白切分为参数序列，首项是可执行文件，为空返回 ErrInvalidTemplate。
2. 占位符必须占满整个参数位置，写作花括号加槽名，槽名可带冒号加类型，类型只接受 text、number、path、token，省略为 text；槽名只允许字母、数字与下划线；残片占位符、空槽名与重复声明同一槽返回 ErrInvalidTemplate。
3. 同一个槽可以在模板中出现多次，但只声明一次，绑定时只取一个值，向量中按出现位置各写一份。
4. 槽外出现分号、竖线、与号、命令替换起始符或换行返回 ErrShellInterpretation；可执行文件是外壳且带解释开关时同样拒绝。
5. 槽数超过 MaxSlots 返回 ErrSlotBudget；单参数长度超过 MaxArgLength 返回 ErrArgLength；向量总长度超过 MaxVectorLength 返回 ErrVectorLength，三类拒绝都不登记。
6. Bind 要求为每个声明槽提供一个值，缺失返回 ErrMissingSlot，传入未声明的键返回 ErrUnknownSlot，模板不存在返回 ErrTemplateUnknown；空字符串是一个合法值，与缺失必须区分开；绑定编号从 1 开始递增。
7. 每个值按槽声明类型校验：number 只允许十进制数字，path 不允许出现上跳片段，token 只允许字母、数字与横线、下划线、点；校验失败返回 ErrValueType 且不产生绑定。
8. 绑定把值作为单独参数元素写入向量，固定参数保持原位置；值里的换行、分号、竖线与命令替换语法按字面量保留，不拆分、不截断、不再解析。
9. Seal 只对已存在且未密封的绑定生效；密封时校验槽数与向量长度，记录身份和参数摘要并返回密封向量，参数摘要是 64 位小写十六进制；重复密封返回 ErrAlreadySealed，未知绑定返回 ErrBindingUnknown。
10. 密封后的向量只读：对同一模板再次 Bind 产生新的绑定，不影响已密封向量；已密封向量不得追加、改写或删除参数，LookupBinding 返回绑定内容与密封标记，Verify 与 Execute 只读取身份与摘要。
11. SetExecutableIdentity 要求程序名与身份非空，否则返回 ErrInvalidRequest；Execute 前必须确认可执行文件身份与密封时一致，确认与执行之间身份变化同样拒绝；程序没有登记身份返回 ErrIdentityUnknown，身份不一致返回 ErrIdentityChanged 且不返回运行计划；绑定编号不存在返回 ErrBindingUnknown，未密封返回 ErrNotSealed。
12. Stats 统计模板数、绑定数、密封数、执行数与拒绝数；Snapshot 与 Restore 保留模板、绑定、密封向量、身份、计数与上限配置，Restore 对空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：向量密封与模板槽数、向量长度校验必须在同一步完成，密封失败的绑定不得留下半密封向量（并发/原子）；绑定只能填充已声明槽，参数顺序严格跟随模板，固定参数位置不得移动（顺序）；参数槽数、单参数长度与向量总长度全部封顶（上限/预算）；密封向量的可执行文件与摘要只由绑定内容与身份决定，重复读取必须一致（确定性）。

请交回带分隔符的值在向量中的元素个数、外壳解释模板的拒绝码，以及身份变更后执行请求的结论。

## 运行方式

```bash
go test ./...
```
