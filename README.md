# batch63-go-safety-auth-19

模块路径：`gsb/batch63-go-safety-auth-19`
包名：`task`
实现文件：`resource_metadata_snapshot.go`
用例目录：`tests/`

## 题面

受保护资源在处理访问令牌时，把不在自身元数据中的签发方也当成了可接受来源；令牌自述的范围比资源声明的范围更大时仍被放行；同一资源换了一份更新版本的元数据后，旧的签发方继续生效。根因是资源没有把自己的元数据登记为按资源标识索引的快照，令牌核对前既没有比对签发方集合，也没有把令牌范围限制在资源声明内。需要在模块 `gsb/batch63-go-safety-auth-19` 的文件 `resource_metadata_snapshot.go` 中实现包名 `task`、核心类型 `ResourceMetadataSnapshot` 的资源元数据快照登记。

公开接口：NewResourceMetadataSnapshot(cfg SnapshotConfig) *ResourceMetadataSnapshot；Config() SnapshotConfig；RegisterSnapshot(meta ResourceMetadata) error；ResourceMetadata(resourceID string) (ResourceMetadata, bool)；Issuers(resourceID string) ([]string, bool)；DeclaredScopes(resourceID string) ([]string, bool)；Authorize(resourceID string, token TokenClaims) (AuthorizationDecision, error)；RevokeResource(resourceID string) error；Resources() []string；Stats() SnapshotStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. RegisterSnapshot 要求资源标识非空、版本大于 0；授权服务器集合与范围集合中的每一项都必须非空，且同一集合内不得重复，否则 ErrInvalidMetadata。
2. 同一资源第一次登记确定版本、授权服务器集合与范围集合；注册数受 MaxResources 约束，新增资源超过上限返回 ErrResourceBudget 且不登记。
3. 同一资源的新快照版本必须严格大于已存版本，否则返回 ErrStaleSnapshot，已存快照保持不变并计入陈旧拒绝次数。
4. 新版本快照整体替换该资源的授权服务器集合与范围集合，之后的核对只按新快照进行。
5. Authorize 要求资源已登记，否则 ErrResourceUnknown，并返回 Accepted 为假、授予为空的决定。
6. 令牌签发方必须逐字符等于快照授权服务器集合中的一项，否则 ErrIssuerNotAllowed，令牌自述不得扩大可接受集合。
7. 令牌的每个范围都必须在快照声明的范围内，任一越界返回 ErrScopeNotGranted，不得部分放行，失败的决定不携带授予。
8. 通过核对的决定 Accepted 为真，携带资源标识、签发方与按字典序升序去重后的已授予范围；令牌未请求任何范围时接受且授予为空。
9. RevokeResource 删除一个资源的快照，之后核对返回 ErrResourceUnknown；重复撤销返回 ErrResourceUnknown。
10. Resources 返回按字典序升序的资源标识；Issuers 与 DeclaredScopes 返回排序后的副本；ResourceMetadata 返回已存版本。
11. Stats 返回资源数、成功登记次数、陈旧拒绝次数、通过次数与拒绝次数；未知资源、签发方不符与范围越界都计入拒绝次数。
12. 快照必须保留每个资源的版本、授权服务器集合、范围集合与计数器；恢复后的版本必须继续拒绝对更旧版本的登记，已撤销资源不得复活。Restore 不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有内容不变；Config 返回构造时的上限。

还有三处容易做错的地方需要自行把握：快照的授权服务器集合为空时不得按任意签发方放行；同一资源标识的两份快照按版本高者为准，不能合并集合；资源标识比较必须逐字符，末尾斜杠不同即不同资源。

硬约束：并发登记与核对必须原子，核对只能看到某一个完整版本，不能看到半份集合（并发/原子）；版本、集合与撤销状态必须随快照往返，恢复后不得让旧版本重新可用（快照/恢复）；资源数按上限失败关闭，预算拒绝不得写入（上限/预算）；范围授予只由快照声明与令牌请求的交集决定，结果按字典序稳定（确定性）。

请交回集合外签发方的拒绝结论、范围越界时的授予结果，以及快照换代后旧签发方是否仍被接受。

## 运行方式

```bash
go test ./...
```
