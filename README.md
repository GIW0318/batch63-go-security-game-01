# batch63-go-safety-sys-09

模块路径：`gsb/batch63-go-safety-sys-09`
包名：`task`
实现文件：`atomic_file_installer.go`
用例目录：`tests/`

## 题面

一次带权限位的特权文件安装后，目标目录里出现了大小为 0 的可见文件，属主尚未设置；另一次安装覆盖了已经存在的目标名，旧文件内容丢失。范围是 gsb/batch63-go-safety-sys-09 的 atomic_file_installer.go，包名 task，核心类型 AtomicFileInstaller，负责目标目录登记、匿名暂存 inode、内容同步、属主与模式设置、无覆盖链接以及目录同步。

公开接口：NewAtomicFileInstaller(cfg InstallConfig) *AtomicFileInstaller；Config() InstallConfig；AddDirectory(dir string) error；Stage(dir string, content []byte) (StagingHandle, error)；Staging(id string) (StagingHandle, bool)；SyncStaging(id string) error；SetOwner(id, owner string) error；SetMode(id string, mode uint32) error；Link(id, name string) (InstallResult, error)；Abort(id string) error；Lookup(dir, name string) (DirectoryEntry, bool)；AuditLog() []AuditEntry；Stats() InstallerStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 目标目录必须是绝对的规范路径且非空，重复登记同一目录必须失败；未知目录上创建暂存必须失败，不得产生不可见残留。
2. 暂存创建时校验内容大小上限；超过上限的请求必须拒绝，且不占用暂存名额。
3. 暂存 inode 数按安装器封顶；达到上限的新暂存失败，已中止或已链接释放的名额可以复用。
4. 暂存创建后状态为 written，必须显式同步内容，同步后状态为 synced；未同步前设置属主、设置模式或链接都必须失败，并保持暂存可继续同步。
5. 同步完成后才能设置属主，属主必须非空；属主设置失败时必须释放暂存，目标名不得出现。
6. 属主设置完成后状态为 owned，才能设置模式，模式不得超过 07777，设置成功后状态为 ready；模式非法时必须释放暂存，且不得发布任何目录项。
7. 链接只接受不含路径分隔符的目标名，空名、点、双点和带斜杠的名字都非法；非法名不得改变暂存状态或目录内容。
8. 链接使用不覆盖语义：目标名已存在时返回目标已存在，原目录项的内容、属主、模式与 inode 标识全部保持不变。
9. 链接成功后目录项必须一次性完整可见，大小等于完整内容，属主与模式与暂存一致，并在同一次操作内完成目录同步；不允许先发布空文件再补内容。
10. 链接成功的暂存不再计入暂存数；中止只能作用于未链接的暂存，中止后状态为 aborted，重复中止必须失败；属主或模式设置失败导致的释放同样计入中止数；链接失败后暂存内容的清理与保留必须有唯一口径。
11. 链接前目标名被其他执行者创建时，失败清理不得覆盖对方目录项；目录同步在链接之后失败时，目录项的可见性只能有一种解释；进程崩溃后匿名暂存的残留归属也必须可判定。
12. 快照必须保留目录、目录项、暂存 inode 的状态与编号计数；恢复后新暂存编号不得与既有编号重复，已链接的目录项内容必须完整。统计返回目录数、暂存数、安装完成数、中止数与审计条数。

硬约束：链接与目录同步的顺序固定，目标名要么完整可见要么不存在（并发/原子）；属主与模式必须在链接前设置完成（顺序）；单文件大小与暂存 inode 数封顶，目录同步按批大小封顶（上限/预算）；目录、暂存状态、目录项与编号计数必须随快照往返（快照/恢复）。

请交回目标名已存在时的失败结果与原目录项内容、属主设置失败后的暂存计数，以及成功安装后目录同步标志的值。

## 运行方式

```bash
go test ./...
```
