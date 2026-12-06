# batch63-go-safety-sys-02

模块路径：`gsb/batch63-go-safety-sys-02`
包名：`task`
实现文件：`sysvipc_key_reuse_guard.go`
用例目录：`tests/`

## 题面

同一台机器上两个服务先后申请同一个进程间通信键，先申请的服务释放对象后，后申请的服务拿到的新对象却被先前的标识继续访问；另一次是对象已经标记删除，仍有新进程不断关联进来，直到最后一个关联退出才真正释放。按键查到的对象归属与权限因此和预期不符，旧标识还能读到新对象的数据，审计记录也分不清访问的是哪一代对象。需要在模块 gsb/batch63-go-safety-sys-02 的文件 sysvipc_key_reuse_guard.go 中实现包名 task、核心类型 SysvipcKeyReuseGuard 的键复用守卫，负责键到对象代际的映射、删除标记的存续、关联计数、权限裁决与代际记录。

公开接口：NewSysvipcKeyReuseGuard(cfg SysvipcConfig) *SysvipcKeyReuseGuard；Config() SysvipcConfig；Create(key int, ownerID, groupID string, mode SysvipcMode) (SysvipcObject, error)；MarkDeleted(key, generation int) error；Attach(key, generation int, peerID, groupID string) (SysvipcAttachment, error)；Detach(attachmentID uint64) error；Operate(attachmentID uint64, op SysvipcOp) error；Check(key, generation int, peerID, groupID string, op SysvipcOp) error；Chown(key, generation int, ownerID string) error；Lookup(key int) (SysvipcObject, bool)；Generations(key int) []int；Attachment(attachmentID uint64) (SysvipcAttachment, bool)；Stats() SysvipcStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

故障与边界：
1. 键必须落在零到键空间上限减一的范围内，属主标识不得为空；越界或空属主返回 ErrInvalidRequest，键空间写满返回 ErrKeySpaceExhausted，仍有活动对象的键再次申请返回 ErrKeyInUse。
2. 新建对象从代际一开始，同一键每次重新申请都在上一代基础上加一；已释放的代际只能出现在代际记录里，不能再被关联或操作。
3. 标记删除要求键与代际同时匹配；对象不存在返回 ErrObjectNotFound，代际不符返回 ErrGenerationMismatch，已经标记删除时再次标记返回 ErrObjectDeleted。
4. 被标记删除的对象拒绝一切新关联并返回 ErrObjectDeleted，已有连接可以继续退出；最后一个关联退出时对象在同一临界区内立即释放，键随即可以重新申请。
5. 关联和操作分别做权限裁决：属主、同组、其他人三类位各自决定读与写；关联要求读位，操作按读位或写位判定；无权限返回 ErrPermissionDenied 且不改变关联计数。
6. 每个对象的关联数封顶，达到上限的新关联返回 ErrAttachmentLimit；同一人可重复关联，每次返回独立标识；退出未知标识返回 ErrAttachmentNotFound。
7. 属主变更只影响变更之后的权限裁决，既有连接不被强制退出，但后续操作按新的属主类别重新判定；属主标识为空返回 ErrInvalidRequest。
8. 每个键保留的代际记录数封顶，超过时淘汰最老的已释放代际；活动对象和已标记删除但仍有连接的对象不得淘汰，没有可淘汰记录时新建返回 ErrObjectLimit。
9. 键复用时旧代际标识必须失效：用旧代际关联或操作返回 ErrGenerationMismatch，查询只返回当前对象；代际编号在快照恢复后不得回退。
10. 最后一个关联退出与新的关联请求同时到达时，若对象已释放则按新代际重新申请，新对象的属主与权限以新申请为准，旧关联不得沿用；若尚未释放则拒绝新的关联请求，删除标记、拒绝与释放在同一临界区推进。
11. 快照保留键、当前对象、代际记录、属主、权限位、删除标记、关联标识与代际计数，恢复后关联标识仍可退出，下一次复用从原代际继续；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变，统计返回键数、对象数、已删除数、关联数与累计释放数。

硬约束：删除标记、拒绝新关联与最终释放在同一临界区提交（并发/原子）；键复用产生的代际单调递增，快照恢复后不得回退（单调/顺序）；键空间、每键代际记录数与每对象关联数同时封顶（上限/预算）。

请交回同一键两次复用前后的代际与旧标识判定、被标记删除对象在最后一个关联退出时的释放计数，以及快照恢复后继续复用的代际值。

## 运行方式

```bash
go test ./...
```
