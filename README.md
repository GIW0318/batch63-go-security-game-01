# batch63-go-safety-vuln-05

模块路径：`gsb/batch63-go-safety-vuln-05`
包名：`task`
实现文件：`toctou_path_fence.go`
用例目录：`tests/`

## 题面

文件预览服务在授权检查之后、真正打开文件之前留出了一段可被利用的空档：检查时看到的是普通文件，打开时同一位置已经换成了另一个文件；中间目录被改名后，服务仍然用旧快照提交了句柄；更隐蔽的一次是目录被整体换到另一个挂载点，设备号已经变化，路径字面却没有变化。范围是 gsb/batch63-go-safety-vuln-05 的 toctou_path_fence.go，核心类型 ToctouPathFence 负责把检查阶段的解析结果固化成快照，并在打开阶段用受限解析复核身份后才提交句柄。

公开接口：NewToctouPathFence(cfg FenceConfig) *ToctouPathFence；Config() FenceConfig；AddRoot(rootPath string) error；AddDir(path string, device, inode int) error；AddFile(path string, device, inode int) error；AddSymlink(path, target string) error；ReplaceFile(path string, device, inode int) error；MoveNode(path, newPath string) error；BumpGeneration(dirPath string) error；Check(path string) (PathSnapshot, error)；Open(snap PathSnapshot) (OpenResult, error)；Release(handle string) error；Attempts() []AttemptRecord；Stats() FenceStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 虚拟树从根目录 / 开始登记，路径必须是规范化的绝对路径且位于某个已登记根的子树内；不在任何根下返回 ErrOutsideRoot，不规范返回 ErrInvalidRequest。
2. 节点重复登记返回 ErrNodeExists，父目录缺失返回 ErrNodeNotFound；根必须是已登记目录，重复登记返回 ErrRootExists，缺失返回 ErrRootNotFound。
3. 每个目录带一个从 1 开始的代际；MoveNode 与 BumpGeneration 推进相关目录的代际，ReplaceFile 只替换文件身份，不推进任何目录代际。
4. Check 逐段展开符号链接，并记录每一段的名称、父目录身份与父目录代际；解析段数超过 MaxPathSegments 返回 ErrPathBudget，快照条目超过 MaxSnapshotEntries 返回 ErrSnapshotBudget，符号链接跳数超限返回 ErrSymlinkLoop。
5. Check 的最终目标必须是普通文件：缺失返回 ErrNodeNotFound，目录返回 ErrNotRegular；成功的快照带自增编号、解析后的真实路径与最终身份。
6. Open 只接受本实例签发且尚未消费的快照；空快照或外来快照返回 ErrSnapshotInvalid，已经提交过的快照返回 ErrSnapshotConsumed。
7. Open 只能使用快照里的段名做受限解析，不得重新走普通解析，也不得跟随新的符号链接；任一段的父身份或代际与快照不同，返回 ErrSnapshotStale。
8. 受限解析得到的最终身份与快照最终身份不同时返回 ErrIdentityChanged；快照失效与身份变化都不得留下活动句柄，已取得的句柄必须释放。
9. 身份比较与句柄提交在同一临界区完成，成功提交后才把快照标记为已消费；Attempts 按发生顺序记录 committed、stale、changed 三种结局，成功结果标记为已校验，各项计数随调用累计。
10. 同一快照的 Open 次数受 MaxVerifyAttempts 限制，超出返回 ErrVerifyBudget；活动句柄数受 MaxOpenHandles 限制，超出返回 ErrHandleBudget；Release 对未知或已释放的句柄返回 ErrHandleNotFound。
11. 快照保存虚拟树、目录代际、已签发快照、活动句柄、处理记录与计数；恢复后未消费的快照仍可使用，Release 仍可关闭已提交的句柄；空载荷或无法识别的载荷返回 ErrBadSnapshot 且状态不变。

另外三处边界要自行判断：中间目录被重命名但最终文件身份未变时如何结论；挂载点覆盖造成设备号变化时旧快照是否仍然有效；快照记录之后某一段被删除又以同名重建，应按身份变化还是按失效处理。

硬约束：打开必须先于身份比较完成，比较必须先于句柄提交，提前提交视为错误；身份比较与句柄提交在同一临界区原子完成；路径段数、快照条目数、校验次数与活动句柄数全部封顶；快照往返不得让已消费的快照重新可用，也不得丢失活动句柄。

请交回最终文件被替换时的中止结论与活动句柄数、中间目录代际变化时的错误值与处理记录结局，以及快照往返前后的活动句柄与计数差异。

## 运行方式

```bash
go test ./...
```
