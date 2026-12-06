# batch63-go-safety-auth-05

模块路径：`gsb/batch63-go-safety-auth-05`
包名：`task`
实现文件：`fido_metadata_snapshot.go`
用例目录：`tests/`

## 题面

认证器元数据整包签名校验失败时，部分条目仍被写进可用状态；新快照删掉某个条目后，旧状态被继续沿用；已撤销的条目在下一份快照里又变回可用。元数据条目的可用状态直接决定认证器能否进入证明策略判定，状态表一旦错乱，后续识别与策略判定都会跟着偏离。需要在模块 gsb/batch63-go-safety-auth-05 的文件 fido_metadata_snapshot.go 中，实现包名 task、核心类型 FidoMetadataSnapshot 的元数据快照：整包验签、代际推进、条目状态、撤销单向、刷新判定、统计、快照与恢复。

公开接口：NewFidoMetadataSnapshot(cfg MetadataConfig) *FidoMetadataSnapshot；Config() MetadataConfig；SetStep(step int)；Apply(payload MetadataPayload) (SnapshotInfo, error)；Entry(aaguid string, generation int) (MetadataEntry, bool)；Status(aaguid string, generation int) (MetadataStatus, bool)；Generation() int；Entries() int；RefreshDue() bool；Stale() bool；Stats() MetadataStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 整包必须带有正整数代际、非空摘要、至少一个条目与正整数刷新步，否则返回 ErrInvalidRequest；同一包内出现重复的认证器标识返回 ErrDuplicateEntry。
2. 验签不通过的整包一条条目都不能采纳，返回 ErrSignatureInvalid；已有快照保持原样，同时把过期标记置为 true，即使此前还没有快照也要记过期。
3. 签发时刻与当前逻辑步的距离超过配置允许偏移的包必须整体拒绝，返回 ErrIssuedTooFar，且不改变任何条目状态。
4. 代际低于当前快照的包返回 ErrStaleGeneration；代际相同且摘要相同视为幂等，返回当前快照摘要信息且不做任何变更；代际相同但摘要不同返回 ErrGenerationConflict。
5. 代际高于当前的包整体替换旧快照，代际只增不减；允许代际跳跃，但新代际必须大于当前代际。
6. 条目状态只有可用与已撤销两种；新快照里声明为已撤销的条目立刻不可用。
7. 撤销是单向的：任何后续快照都不得把已撤销条目恢复为可用，即使新包把它写成可用。
8. 新快照缺少旧快照中的条目时按撤销处理，不能沿用旧状态，也不能把该条目从状态表中抹掉。
9. 条目查询必须绑定快照代际：Entry 与 Status 只有在该代际等于当前代际时才返回内容，旧代际查询一律返回 false。
10. RefreshDue 在没有快照时为 false；当前逻辑步达到或超过快照的刷新步时为 true。
11. Stats 返回当前代际、条目数、已撤销条目数与过期标记；Generation 在没有快照时返回 0；Entries 返回当前条目数。
12. 快照必须保留当前代际、摘要、条目状态、已撤销集合、刷新步与配置的允许偏移，恢复后下一次 Apply 必须从恢复的代际继续判定；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有快照不变。

硬约束：整包验签失败不得部分采纳，任何条目都不能进入可用状态（原子/失败关闭）；快照代际只能以更高值替换，同代际不同摘要视为冲突（顺序/幂等）；撤销单向，后续快照不得恢复已撤销条目（幂等/顺序）；签发偏移与摘要冲突都必须在落盘前拒绝（上限/预算）。

请交回验签失败前后的代际与条目状态、同代际同摘要重复提交的结果，以及撤销条目在更高代际快照中的最终状态。

## 运行方式

```bash
go test ./...
```
