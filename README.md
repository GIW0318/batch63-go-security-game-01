# batch63-go-safety-auth-16

模块路径：`gsb/batch63-go-safety-auth-16`
包名：`task`
实现文件：`partitioned_cookie_jar.go`
用例目录：`tests/`

## 题面

同一嵌入站点的会话 Cookie 在不同顶层站点之间被互相看到，删除一个嵌入页面的 Cookie 后另一个页面的同名记录也一起消失，顶层站点变化后旧分区仍能读回同一个会话值。这些现象说明存储键只包含 Cookie 名而没有把顶层站点与嵌入站点一起纳入，写入与读取都缺少分区一致性核对，跨分区读取也无法安静地返回无结果。需要在模块 `gsb/batch63-go-safety-auth-16` 的文件 `partitioned_cookie_jar.go` 中实现包名 `task`、核心类型 `PartitionedCookieJar` 的分区会话 Cookie 存储。

公开接口：NewPartitionedCookieJar(cfg JarConfig) *PartitionedCookieJar；Config() JarConfig；SetNow(now time.Time)；NormalizePartition(topLevelSite, embeddedSite string) (PartitionKey, error)；Write(partition PartitionKey, name, value string) (PartitionedCookie, error)；Read(partition PartitionKey, name string) (PartitionedCookie, bool)；Delete(partition PartitionKey, name string) error；DeletePartition(partition PartitionKey) error；RotateGeneration(partition PartitionKey) (int, error)；Stats() JarStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 分区键由顶层站点与嵌入站点共同构成，两者都必填；任一为空或只有空白返回 ErrPartitionRequired，不得退化成不带分区的全局 Cookie。
2. NormalizePartition 只保留 scheme 与 host，scheme 与 host 转小写；https 的 443 与 http 的 80 省略，其他端口保留；路径、查询与片段丢弃；两个输入都必须带 scheme 与 host，否则返回 ErrPartitionRequired。
3. 规范化后的组合不同即视为不同分区；其余方法可以使用 NormalizePartition 返回的键，也可以传入未规范化的分区键，内部一律先规范化再比较。
4. Write 要求 Cookie 名非空且不含空白、值非空，否则返回 ErrInvalidRequest；写入前先规范化分区键。
5. 同一分区内同名 Cookie 只有一条记录；重复写入覆盖值摘要，写入代际与写入时刻保持首次写入的值，不重复占用条数上限。
6. 每个分区的 Cookie 条数受 MaxCookiesPerPartition 约束；新增名字且已达上限返回 ErrCookieBudget，不写入也不驱逐已有记录；非正上限表示不限制。
7. 不同分区数量受 MaxPartitions 约束；创建新分区超过上限返回 ErrPartitionBudget，不留下空分区；已有分区内的写入不受影响。
8. Read 只在规范化后的分区键与写入时完全一致时返回记录，否则返回零值与 false；未写入的名字同样返回 false，两种情况不作区分。
9. Delete 只删除指定分区中指定名字的记录，记录不存在返回 ErrCookieNotFound；DeletePartition 删除一个分区的全部记录并释放该分区，分区不存在返回 ErrPartitionNotFound。
10. RotateGeneration 将分区写入代际加一并保留分区，旧代际的全部记录随即不可读；后续写入使用新代际；分区不存在返回 ErrPartitionNotFound。
11. Stats 返回分区数、当前可读 Cookie 数与被预算拒绝的写入次数；被拒绝的非法参数不计入拒绝次数。
12. 快照必须保留分区键、全部记录、写入代际与分区占用；恢复后代际从原值继续递增，旧代际记录仍不可读，下一次轮换不得回到 1。Restore 不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有内容不变；Config 返回构造时的上限。

还有三处容易做错的地方需要自行把握：同一主机在不同顶层站点下必须视为不同分区；分区键中的站点若是不透明源，必须按序列化字符串比较，不能尝试解析主机名；删除只能作用于指定分区，不得清除其他分区的同名 Cookie。

硬约束：同一分区同名 Cookie 的并发写入只能留下一条记录并给出同一代际（并发/原子）；写入代际必须随快照往返且恢复后继续递增（快照/恢复）；分区数与每分区条数都必须失败关闭，预算拒绝不得改变已有记录（上限/预算）；值摘要只由 Cookie 值与所在分区决定，相同输入在任何调用顺序下都稳定（确定性）。

请交回跨分区读取的可见性结论、分区轮换前后的可读 Cookie 数量，以及写入达到上限时的拒绝计数。

## 运行方式

```bash
go test ./...
```
