# batch63-go-safety-vuln-10

模块路径：`gsb/batch63-go-safety-vuln-10`
包名：`task`
实现文件：`bidi_control_guard.go`
用例目录：`tests/`

## 题面

一段源码在浏览器里显示成无害的注释，按字节复制到构建机后却执行了另一段调用：控制字符把注释尾部重新排序，标识符在显示顺序与逻辑顺序之间被拆开又拼回；同一文件在不同编辑器里看到的分行归属也不一致。需要在模块 gsb/batch63-go-safety-vuln-10 的文件 bidi_control_guard.go 中实现包名 task、核心类型 BidiControlGuard 的双向控制字符扫描组件，按码点顺序维护嵌入栈，识别未闭合与不匹配，并留下令牌重排证据。

公开接口：NewBidiControlGuard(cfg BidiGuardConfig) *BidiControlGuard；Config() BidiGuardConfig；ClassifyRune(r rune) BidiClass；ScanLine(line string, number int) BidiLineVerdict；Scan(source string) (BidiScanReport, error)；Tokenize(line string) []BidiToken；LogicalTokens(line string) []BidiToken；Strip(source string) string；Evidence() []BidiEvidence；Stats() BidiGuardStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 嵌入符 LRE 与 RLE、覆盖符 LRO 与 RLO、隔离符 LRI、RLI 与 FSI、终止符 PDF 与 PDI 必须分类准确，其余码点归为无控制类。
2. 每行独立维护一个栈；嵌入与覆盖只能由 PDF 关闭，隔离只能由 PDI 关闭，终止符必须匹配最近的同类开启，不匹配或栈空即栈下溢。
3. 栈下溢把整行判为拒绝并记录下溢证据；行结束时仍有未关闭控制字符，把该行判为可疑并记录未闭合证据。
4. 嵌套深度超过 MaxDepth 或单行码点数超过 MaxLineRunes 时整行拒绝，两种超限分别记录深度与行长证据。
5. 标识符、字符串字面量与注释中的控制字符同样参与配对检查，不能因为位于字面量内部就跳过。
6. 把控制字符当作分隔符得到的标识符与字符串令牌序列，与控制字符移除后的序列不一致时，记录重排证据并把该行判为可疑。
7. 覆盖类控制字符落在标识符内部时，除重排证据外还要记录覆盖位置证据，列号按一基码点计。
8. 行判定只有三种结果：干净、可疑、拒绝；报告逐行给出判定、未闭合深度、是否重排、令牌与证据。
9. 证据按行号与列号顺序保留，超过 MaxEvidence 只保留前若干条，但可疑行数与拒绝行数必须完整统计。
10. Strip 只移除全部双向控制字符，其余码点顺序不变；Tokenize 与控制字符移除后的令牌化必须给出可比对的序列。
11. 统计累计行数、可疑行数、拒绝行数、控制字符数与保留证据数；Reset 清零统计与证据但保留配置。
12. 同一份源码被并发扫描时，各行判定互不影响且累计统计不丢失；快照保留配置、统计与证据，恢复拒绝损坏载荷并保持原状态。

硬约束：入栈、终止符匹配与行级判定必须在同一次扫描步骤内完成，不能先记证据再补配对（原子性）；终止符必须按后进先出匹配最近的同类开启，跨类关闭按不匹配处理（顺序）；嵌套深度、单行码点数与证据条数都必须封顶（上限/预算）。

验收：交回一段含嵌入、覆盖、隔离与未闭合控制的源码逐行判定表，写明栈深度变化、重排证据与统计口径；随附检查必须全绿，不允许改检查或针对固定输入写死；实现只能依赖标准库，并发扫描和快照往返请自行回归。

## 运行方式

```bash
go test ./...
```
