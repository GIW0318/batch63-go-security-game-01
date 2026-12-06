# batch63-go-safety-auth-01

模块路径：`gsb/batch63-go-safety-auth-01`
包名：`task`
实现文件：`fido_large_blob_slot.go`
用例目录：`tests/`

## 题面

认证器为每个凭据各留一块大块数据槽，写入后却出现新旧字节拼接的半段内容；声明长度与实际字节数不一致的写入被接受；凭据删除后旧标识仍能读回原槽内容。需要在模块 gsb/batch63-go-safety-auth-01 的文件 fido_large_blob_slot.go 中，实现包名 task、核心类型 FidoLargeBlobSlot 的每凭据大块数据槽：凭据登记与删除、整段写入、按版本读取、额度核算、统计、快照与恢复。

公开接口：NewFidoLargeBlobSlot(cfg SlotConfig) *FidoLargeBlobSlot；Config() SlotConfig；RegisterCredential(credentialID string, quota int) error；DeleteCredential(credentialID string) error；Write(w SlotWrite) (SlotRecord, error)；Read(credentialID string, version, length int) ([]byte, error)；Inspect(credentialID string) (SlotRecord, bool)；Version(credentialID string) int；RemainingQuota(credentialID string) (int, error)；Stats() SlotStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 凭据标识去掉空白后必须非空，否则返回 ErrInvalidRequest；同一标识重复登记返回 ErrCredentialExists；登记额度不大于零时使用配置里的默认额度，默认额度也不大于零则返回 ErrInvalidRequest。
2. 未登记的凭据做写入、读取、查询剩余额度或删除都返回 ErrCredentialNotFound；Version 对未登记凭据返回 0；Inspect 对尚未写入的槽返回 false。
3. 写入携带期望版本：当前槽版本与期望版本不一致时返回 ErrVersionMismatch，旧槽内容与版本都保持不变；首次写入的期望版本为 0。
4. 声明长度必须等于载荷的实际字节数，否则返回 ErrLengthMismatch 并保留旧槽；声明长度为负按长度不符处理。
5. 单次写入的载荷字节数超过该凭据额度时返回 ErrQuotaExceeded，不创建也不替换槽，剩余额度保持不变。
6. 首次成功写入的槽版本为 1，之后每次成功写入版本加一且只增不减；写入来源为空返回 ErrInvalidRequest。
7. 一个槽的压缩标记在首次写入时确定，后续写入必须与之一致，否则返回 ErrCompressionConflict 且旧槽不变；额度只按实际存入的字节数计算。
8. 读取必须携带当前槽版本，版本不符返回 ErrVersionMismatch 且不返回任何字节；对已登记但未写入的槽读取返回 ErrSlotEmpty。
9. 读取长度必须为正；读取长度超过当前槽长度必须返回错误，不能截断返回；合法读取返回从槽首开始的等长字节副本，调用方修改返回值不影响槽内内容。
10. 同一凭据并发提交两次写入只能有一次成功，另一次必须看到版本冲突，不能把两次载荷拼在一起，也不能让两次写入都改变槽版本。
11. 凭据删除后其槽必须一并消失，不能按旧凭据标识再读出内容；删除未登记凭据返回 ErrCredentialNotFound。
12. 快照必须保留默认额度、每个凭据的额度、槽版本、压缩标记、写入来源与完整字节内容，恢复后下一次写入必须从恢复的版本继续递增；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变；Stats 返回已登记凭据数、已写入槽数与占用字节数。

硬约束：写入按期望版本做比较提交，同一凭据的并发写入只能产生一个可见结果（并发/原子）；槽版本只增不减，读取必须按版本核对（顺序/幂等）；单凭据额度是硬上限，超限必须失败关闭且不出现半段可见状态（上限/预算）；快照与恢复必须完整往返额度、版本、标记和字节内容（快照/恢复）。

请交回同一凭据两次写入前后的版本与字节对照、超限和压缩标记冲突被拒时的剩余额度，以及快照恢复后继续写入得到的版本号。

## 运行方式

```bash
go test ./...
```
