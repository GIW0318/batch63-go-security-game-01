# batch63-go-safety-auth-20

模块路径：`gsb/batch63-go-safety-auth-20`
包名：`task`
实现文件：`scim_filter_compiler.go`
用例目录：`tests/`

## 题面

过滤表达式在资源上执行时，引用了模式之外的属性却被当成空值参与比较；嵌套过深的表达式被悄悄截短后继续求值；标记为精确大小写的属性在比较时却被统一忽略大小写。根因是表达式没有先编译成受预算约束的谓词树，属性引用也没有在求值前对照资源模式核对。需要在模块 `gsb/batch63-go-safety-auth-20` 的文件 `scim_filter_compiler.go` 中实现包名 `task`、核心类型 `ScimFilterCompiler` 的过滤表达式编译与求值。

公开接口：NewScimFilterCompiler(cfg FilterConfig) *ScimFilterCompiler；Config() FilterConfig；RegisterAttribute(schema AttributeSchema) error；Schema(name string) (AttributeSchema, bool)；Attributes() []string；Compile(expression string) (CompiledFilter, error)；Evaluate(filter CompiledFilter, attrs map[string]string) (bool, error)；Stats() FilterStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. RegisterAttribute 要求属性名非空；同名同模式重复登记视为成功；同名不同模式返回 ErrAttributeExists 并保留首次登记。
2. 属性名与属性值的大小写规则由模式中的 CaseExact 决定；CaseExact 为真时按字节精确比较，为假时按 ASCII 大小写不敏感比较。Filterable 为假的属性不能出现在表达式中。
3. Compile 支持比较谓词 attr op "value"，运算符为 eq、ne、co、sw；值必须写成双引号字符串；记号之间以空白或括号分隔。
4. 表达式支持 and、or、not 与圆括号，优先级为 not 高于 and 高于 or，同级左结合；not 作用于其后的整个比较谓词或括号表达式；括号只改变结合方式，不计入节点总量。
5. 每个比较谓词计一个节点、深度为一；not 计一个节点，深度为子节点深度加一；and 与 or 计一个节点，深度为较深子节点深度加一。
6. 每个属性引用必须在模式中登记且 Filterable 为真；未知属性返回 ErrUnknownAttribute，不可过滤属性返回 ErrNotFilterable，整条表达式不产生编译结果。
7. 解析失败返回 ErrSyntax；节点总量超过 MaxNodes 返回 ErrNodeBudget；深度超过 MaxDepth 返回 ErrDepthBudget；非正的 MaxNodes 或 MaxDepth 表示不限制；预算核对在整条表达式解析完成后进行。
8. 编译成功返回原始表达式、节点总量、深度与按字典序升序去重的属性名列表；Attributes 返回按字典序升序的已登记属性名；所有失败都计入拒绝次数。
9. Evaluate 要求传入非空编译结果，否则 ErrInvalidRequest；资源缺少某个属性时，该比较谓词一律为假，ne 也不例外。
10. eq 与 ne 按模式的大小写语义比较字符串；co 与 sw 分别判断包含与前缀，大小写语义同样按模式决定。
11. Stats 返回成功编译数、拒绝数与成功求值次数；求值次数在每次成功返回匹配结果时加一。
12. 快照必须保留属性模式与计数器；恢复后模式与计数一致，已编译结果仍可用于求值。Restore 不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有内容不变；Config 返回构造时的预算。

还有三处容易做错的地方需要自行把握：逻辑运算的短路不得跳过预算统计，整条表达式仍须先完成编译；属性名含扩展前缀时必须按完整命名空间匹配，不能剥离前缀；空表达式与仅含空白的表达式必须拒绝，不能视为匹配全部。

硬约束：节点总量与嵌套深度必须在预算内，超出即整条拒绝且不产生部分谓词树（上限/预算）；大小写语义只按属性模式声明执行，不得全局统一（确定性）；属性模式与计数器必须随快照往返，恢复后不得丢失或改写（快照/恢复）；并发登记、编译与求值必须原子，任何一次求值只能看到一份完整模式（并发/原子）。

请交回模式外属性与超预算表达式各自的拒绝结论、大小写语义在两个属性上的差异，以及快照恢复后计数器与模式的一致性。

## 运行方式

```bash
go test ./...
```
