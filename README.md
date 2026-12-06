# batch63-go-safety-net-02

模块路径：`gsb/batch63-go-safety-net-02`
包名：`task`
实现文件：`smb_session_transcript.go`
用例目录：`tests/`

## 题面

会话建立转录在三个方向出现不一致：协商请求与协商回执之间的摘要与后续两段建立消息各自独立计算后再拼接，导致中间缺失一段时最终值仍然相同；两次会话建立消息被交换顺序后，链校验没有失败；重放的协商回执被当作新链的起点，旧连接因此重新进入已认证状态。需要在模块 `gsb/batch63-go-safety-net-02` 的文件 `smb_session_transcript.go` 中实现包名 `task`、核心类型 `SmbSessionTranscript` 的转录链：登记方言、按固定顺序接入四段消息、滚动摘要校验、链完成判定。

公开接口：NewSmbSessionTranscript(cfg TranscriptConfig) *SmbSessionTranscript；Config() TranscriptConfig；Negotiate(dialects []string, fields []Field) (Segment, error)；NegotiateReply(dialect string, fields []Field) (Segment, error)；FirstSetup(fields []Field) (Segment, error)；SecondSetup(fields []Field) (Segment, error)；Append(seg Segment) error；ExpectedDigest() []byte；Status() TranscriptStatus；Verify() error；Stats() TranscriptStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 协商请求必须给出至少一个方言，且至少一个方言在 SupportedDialects 内，否则返回 ErrNoSharedDialect；空白方言、空字段名或重复字段名返回 ErrInvalidSegment。
2. 协商请求段不携带已选方言；协商回执必须从发起方给出的方言与登记方言的交集中选择，未提供或未登记都返回 ErrDialectMismatch。
3. 四段消息的顺序固定为协商请求、协商回执、第一次建立、第二次建立，任何跳段或错位返回 ErrUnexpectedSegment 并终止当前链；方言确定后，可选字段必须按同一布局规范化，不得因方言不同而改变字段顺序或省略规则。
4. 每段摘要以上一段摘要为输入，首段从固定起点开始；同一组输入在两个实例上必须得到完全相同的四段摘要。
5. Append 在接入前重算下一段摘要并与段内摘要逐字节比较，不一致返回 ErrDigestMismatch；接入失败时链状态不得前进；重放的同段消息必须因摘要不符被拒绝，不得被当作新链起点。
6. 除协商请求外，后续三段携带的方言必须与已选方言一致，不一致返回 ErrDialectMismatch。
7. 累计规范化字节数不得超过 MaxTranscriptBytes，超限返回 ErrTranscriptBudget 且不保存该段；非正上限表示不设上限。
8. 只有四段全部接入后才进入 complete 且 Authenticated 为 true；此前 Verify 返回 ErrChainIncomplete，Status 不得报告已认证；complete 后再次收到协商或建立消息必须拒绝。
9. Verify 在 complete 后重算整条链，任何历史段摘要被替换都返回 ErrDigestMismatch。
10. Status 返回阶段、已选方言、段数、当前滚动摘要与已认证标记；ExpectedDigest 返回下一段应以此为基础的摘要。
11. 快照必须保留方言集合、已选方言、四段历史摘要与字节计数；恢复后可从中间阶段继续接入剩余段；Restore 遇到空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有链不变。
12. Stats 返回已接入段数、被拒绝次数与累计字节数；Config 返回构造时的方言集合与字节上限。

硬约束：同一实例上的并发 Append 必须原子，同一段只能被接入一次，其余并发调用不得重复推进摘要或计数（并发/原子）；链的固定顺序与滚动摘要必须同时成立，任何乱序、缺失或替换都要终止链（顺序/确定性）；摘要只由段内容与上一段摘要决定，不含时刻、随机数或调用次数（确定性）；恢复后的链必须从快照摘要继续，下一次接入的摘要不得从固定起点重新计算（快照/恢复）。

请交回四段摘要的串接关系、乱序接入时的错误码与链状态，以及快照恢复后继续接入得到的最终摘要。

## 运行方式

```bash
go test ./...
```
