# batch63-go-safety-sys-05

模块路径：`gsb/batch63-go-safety-sys-05`
包名：`task`
实现文件：`block_identity_pinner.go`
用例目录：`tests/`

## 题面

一台机器重启后挂载脚本按原来的设备节点名找盘，节点名没变但背后的盘已经换成另一块同型号设备，结果把不该挂载的文件系统挂了上去；另一次是同一块盘的两个节点同时出现，脚本按先到先得挂载成功，事后才发现两个节点指向同一个稳定标识。设备热插拔后节点名复用了旧名字，配置里只记节点名，也无法判断身份是否一致。需要在模块 gsb/batch63-go-safety-sys-05 的文件 block_identity_pinner.go 中实现包名 task、核心类型 BlockIdentityPinner 的块设备身份固定器，负责稳定标识采集、节点映射、冲突标记、挂载前核对与冲突隔离策略。

公开接口：NewBlockIdentityPinner(cfg PinnerConfig) *BlockIdentityPinner；Config() PinnerConfig；Discover(node string, identity DeviceIdentity) (BlockNode, error)；Reidentify(node string, identity DeviceIdentity) (BlockNode, error)；Remove(node string) error；Bind(identity DeviceIdentity) (MountBinding, error)；AllowMount(bindingID uint64, node string) error；Lookup(node string) (BlockNode, bool)；ConflictNodes() []string；Stats() PinnerStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

故障与边界：
1. 稳定标识由出厂编号、全球标识与设备大小组成，节点名与标识字段都不得为空，设备大小必须为正；字段长度超过上限返回 ErrIdentityTooLong，出厂编号与全球标识都为空返回 ErrIdentityIncomplete。
2. 发现阶段为每个节点建立节点到标识的映射并分配设备编号；同一节点重复上报完全相同的标识视为成功并返回原编号，不重复占用节点上限。
3. 同一节点上报不同标识返回 ErrIdentityChanged，必须走重新识别；重新识别会替换映射并重算冲突，之后旧标识不能再用于该节点核对。
4. 同一稳定标识出现在两个及以上节点时，这些节点全部标记为冲突，节点个数达到上限返回 ErrNodeLimit，冲突节点个数达到上限返回 ErrConflictLimit；冲突出现后不得有任何节点被允许挂载。
5. 冲突节点拒绝绑定与挂载；冲突只在承载该标识的节点减少到至多一个时解除，解除后剩余节点恢复可挂载。
6. 绑定保存的是标识组合而不是节点名；绑定数达到上限返回 ErrBindingLimit，标识处于冲突状态时绑定返回 ErrIdentityConflict。
7. 挂载前核对要求当前节点标识与绑定标识逐字段一致且设备大小不变；任一字段不同返回 ErrIdentityMismatch，节点不存在返回 ErrNodeUnknown，绑定不存在返回 ErrBindingNotFound。
8. 节点名相同但标识不同只影响该节点：原绑定对新标识不再匹配，必须按新标识重新绑定后才能挂载；按节点名复用旧绑定不得成功；出厂编号缺失时按全球标识与设备大小匹配，不得仅凭设备大小认定同一设备。
9. 移除节点会删除映射并重算冲突；移除后该节点查询返回不存在，指向它的挂载核对返回 ErrNodeUnknown，其他节点的冲突状态随之更新。
10. 快照保留节点映射、稳定标识、设备编号、冲突集合、绑定与计数器；恢复后冲突状态与绑定编号继续有效，空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。
11. 发现、重新识别、移除与挂载核对在同一临界区推进，冲突标记与挂载允许不能出现中间态；统计返回节点个数、冲突节点个数、绑定数与拒绝核对次数。

硬约束：标识核对与挂载允许判定在同一临界区完成（并发/原子）；稳定标识、节点映射与冲突集合随快照往返（快照/恢复）；标识长度、节点映射数与冲突节点个数同时封顶（上限/预算）。

请交回同一标识出现在两个节点后的冲突节点清单与挂载核对结果、节点名复用但标识变化时的失败返回值，以及快照恢复后冲突集合的规模。

## 运行方式

```bash
go test ./...
```
