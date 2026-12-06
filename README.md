# batch63-go-safety-vuln-01

模块路径：`gsb/batch63-go-safety-vuln-01`
包名：`task`
实现文件：`ber_nested_length_guard.go`
用例目录：`tests/`

## 题面

一份构造类型的报文改成不定长编码后仍然解析成功，跟在它后面的元素被吞进了上一层；原始类型写了不定长也没有被拦住；缺少终止标记的报文一直读到输入末尾才报错，调用方拿不到栈里还剩几层。范围是 gsb/batch63-go-safety-vuln-01 的 ber_nested_length_guard.go，包名 task，核心类型 BerNestedLengthGuard，负责标识与长度读取、嵌套栈与终止标记配对、预算校验以及规范形式比对。

公开接口：NewBerNestedLengthGuard(cfg BerConfig) *BerNestedLengthGuard；Config() BerConfig；Parse(data []byte) (BerDocument, error)；Inspect(data []byte) ([]BerElement, error)；Canonical(data []byte) ([]byte, error)；IsCanonical(data []byte) (bool, error)；EncodeLength(n int) []byte；TagText(tag BerTag) string；Stats() BerStats；ResetStats()；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 空输入返回 ErrInvalidRequest；单元素长度超过 MaxElementLength 返回 ErrElementLength；元素总数超过 MaxElements 返回 ErrElementBudget；嵌套深度超过 MaxDepth 返回 ErrDepthBudget，恰好达到上限时已有构造元素仍可正常关闭。
2. 标识字节按类两位、构造位一位、编号五位读取；编号为 31 的多字节标识返回 ErrUnsupportedTag；构造位决定该元素是否允许承载子元素。
3. 长度支持短形式与一到四字节长形式；长形式带前导零、长度字节超过四个、以及除 0x80 以外的不定长写法都按非规范处理；声明长度超过剩余输入返回 ErrTruncated。
4. 不定长只允许出现在构造类型上；原始类型使用不定长返回 ErrIndefinitePrimitive，报错前不消耗任何子元素。
5. 终止标记只能关闭最近一个尚未关闭的不定长构造元素；栈里没有对应帧时出现终止标记返回 ErrUnexpectedEOC；输入读完仍有未关闭帧返回 ErrUnbalancedEOC。
6. 解析失败时返回 BerParseError，其中 Code 是上面的具体错误，Depth 是失败时未关闭帧的数量，Offset 是从 0 开始的失败字节偏移；失败不产生文档结果。
7. 结构解析成功后按规范形式重新编码：不定长构造改为定长、终止标记移除、长度一律取最短形式；重新编码结果与输入逐字节比较，不一致返回 ErrNonCanonical；未知标记按原标识与内容保留，文档记录最大元素深度，规范字节的 SHA-256 小写十六进制记为摘要。
8. 布尔元素内容必须恰好一个字节且取值为 0x00 或 0xFF；整数元素内容必须是最小符号扩展；违反按非规范拒绝并归到 ErrNonCanonical。
9. 子元素的内容严格限制在父元素声明的边界内，越过父元素边界返回 ErrTruncated，且不读取父元素之外的字节。
10. Inspect 只做结构解析与预算校验，跳过规范形式比较，元素表中不定长元素的长度记为 -1；Canonical 做完整校验并返回规范字节；IsCanonical 对合法且规范的输入返回 true，对结构合法但非规范的输入返回 false 且不报错。
11. EncodeLength 对非负长度返回最短形式长度字节，负数返回空切片；TagText 按类、构造位与编号生成稳定文本，供错误信息与调用方识别。
12. Stats 统计解析次数、成功次数、拒绝次数、非规范拒绝次数与观察到的最深栈深度，ResetStats 清零全部计数；Snapshot 与 Restore 保留上限配置、计数与最深深度，Restore 对空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：栈的压入弹出、元素计数与长度预算扣减必须在同一步完成，失败解析不得留下半个元素（并发/原子）；终止标记只能关闭最近未关闭的构造元素，元素内容严格限制在自身边界内（顺序）；嵌套深度、元素总数与单元素长度全部封顶（上限/预算）；同一输入无论解析多少次都必须得到同一规范字节与同一深度报告（确定性）。

请交回不定长字段被拒绝的错误码与栈深度、规范重编码与输入的字节长度对照，以及深度预算耗尽时的失败描述。

## 运行方式

```bash
go test ./...
```
