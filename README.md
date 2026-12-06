# batch63-go-safety-auth-17

模块路径：`gsb/batch63-go-safety-auth-17`
包名：`task`
实现文件：`mdl_reader_auth_session.go`
用例目录：`tests/`

## 题面

移动证件读取器在核验通过后仍生成了回执，但把读取器证书换成另一份同样有效的证书后，回执依旧签发；同一个会话被重复提交时生成了第二份回执；会话转录摘要与设备请求对不上时也没有任何拒绝。根因是读取器认证只检查了证书本身，没有把设备请求、读取器证书与请求标识绑定成一次会话，也没有限定证书用途与回执次数。需要在模块 `gsb/batch63-go-safety-auth-17` 的文件 `mdl_reader_auth_session.go` 中实现包名 `task`、核心类型 `MdlReaderAuthSession` 的读取器认证会话。

公开接口：NewMdlReaderAuthSession(cfg ReaderAuthConfig) *MdlReaderAuthSession；Config() ReaderAuthConfig；SetNow(now time.Time)；RegisterTrustAnchor(anchor string) error；RegisterReader(subject string) error；BeginSession(sessionID string, req DeviceRequest) error；BindReader(sessionID string, cert ReaderCertificate) error；Verify(sessionID string) error；TranscriptDigest(sessionID string) (string, bool)；IssueReceipt(sessionID string) (ReaderReceipt, error)；Lookup(sessionID string) (ReaderSession, bool)；Stats() ReaderAuthStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. RegisterTrustAnchor 与 RegisterReader 要求非空且不含空白，否则 ErrInvalidRequest；重复登记同一值视为成功。
2. BeginSession 要求会话标识、请求标识与请求原始字节都非空，否则 ErrInvalidRequest；会话标识重复返回 ErrSessionExists；新会话处于 request-received 阶段，并记录请求标识。
3. BindReader 要求会话存在且未关闭，证书主体、锚点、原始字节非空，用途列表至少一项，否则 ErrInvalidRequest；一次会话只接受一份证书，第二次绑定返回 ErrInvalidRequest；绑定成功记录读取器主体。
4. 绑定成功即按设备请求原始字节与证书原始字节计算会话转录摘要并保存，两段字节的顺序固定；TranscriptDigest 在绑定成功后返回该摘要。
5. Verify 要求会话存在且未关闭；证书锚点未登记返回 ErrUnknownTrustAnchor；用途缺少 document-read 返回 ErrCertificateRejected；被拒绝的核验计入拒绝次数，会话保持未核验状态，可以补齐登记后再次核验。
6. 核验通过后阶段变为 reader-verified；再次核验同一会话返回成功。用途判断按列表精确匹配，大小写不同不算匹配。
7. IssueReceipt 要求会话已核验，否则 ErrReaderNotVerified；会话不存在返回 ErrSessionNotFound。
8. 回执包含会话标识、请求标识、读取器主体、会话转录摘要与签发时刻，签发时刻取模块时钟。
9. 同一会话只能生成一份回执，第二次调用返回 ErrReceiptExists 且不覆盖已生成回执；回执生成后会话关闭，Lookup 显示 receipt-issued 且 ReceiptIssued 为真。
10. 回执生成后对该会话的绑证书与核验返回 ErrSessionClosed；用同一会话标识重新开会话返回 ErrSessionExists。
11. Stats 返回信任锚数、登记读取器数、会话数、回执数与核验拒绝次数；快照必须保留锚点、读取器、计数器、会话阶段、证书摘要与回执，恢复后的会话不得重新可核验或再次签发回执；恢复后的已核验未签发会话仍可签发一次。Restore 不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有内容不变；Config 返回构造时的上限。

还有三处容易做错的地方需要自行把握：读取器证书本身有效但主体与登记读取器不一致时必须拒绝；会话转录摘要必须按原始字节计算，不能按解析后的字段重排；回执生成后迟到的请求不得复用原转录。

硬约束：同一会话的并发签发只能产生一份回执，其余调用必须看到 ErrReceiptExists（并发/原子）；会话阶段与回执必须随快照往返，恢复后不得重新打开已关闭会话（快照/恢复）；每会话一份回执、每会话一份证书，顺序不符必须失败关闭（幂等/顺序）；转录摘要只由两段原始字节按固定顺序决定，相同输入在任何调用顺序下都稳定（确定性）。

请交回替换读取器证书前后的回执结论、重复签发的拒绝情况，以及快照恢复后已关闭会话的可核验状态。

## 运行方式

```bash
go test ./...
```
