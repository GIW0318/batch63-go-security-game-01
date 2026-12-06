# batch63-go-safety-vuln-06

模块路径：`gsb/batch63-go-safety-vuln-06`
包名：`task`
实现文件：`sumdb_treehead_guard.go`
用例目录：`tests/`

## 题面

模块校验服务依赖本地缓存的树头来确认依赖是否被篡改，但最近的运行记录里有三种异常：某次树头的树大小没有变化、根哈希却换了，服务仍然继续下载；另一次新树头的树大小比缓存值小，旧根被直接覆盖；还有一次新树头缺少完整的包含证明，服务却把它记成了当前根。范围是 gsb/batch63-go-safety-vuln-06 的 sumdb_treehead_guard.go，核心类型 SumdbTreeheadGuard 负责验签、单调推进树头、缓存证明节点，并在同一树大小出现不同根时冻结对应模块路径的下载。

公开接口：NewSumdbTreeheadGuard(cfg TreeheadConfig) *SumdbTreeheadGuard；Config() TreeheadConfig；AddSigner(signerID, key string) error；SignerCount() int；SignatureFor(signerID, key, rootHash string, size int64) string；CombineNodes(left, right string) string；AcceptTreehead(modulePath string, head SignedTreehead, proof []ProofNode) (TreeheadRecord, error)；VerifyModule(modulePath, recordHash string, size int64, proof []ProofNode) error；LookupHead(size int64) (TreeheadRecord, bool)；CurrentHead() (TreeheadRecord, bool)；Freeze(modulePath string) error；Unfreeze(modulePath string) error；IsFrozen(modulePath string) bool；Stats() GuardianStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 签名者只增不减；标识或密钥为空返回 ErrInvalidRequest，重复登记返回 ErrSignerExists，数量超过 MaxSigners 返回 ErrSignerBudget。
2. SignatureFor 与 CombineNodes 是双方共用的编码：同一输入必须得到同一结果，树大小参与签名，节点顺序参与合并。
3. AcceptTreehead 先校验模块路径、树大小与根哈希非空，再依次检查冻结标记、签名者与签名；不通过时分别返回 ErrInvalidRequest、ErrFrozen、ErrUnknownSigner、ErrBadSignature，当前根保持不变，每次被拒绝的提交都让 Rejections 加一。
4. 首个树头必须带空证明；已有当前根时，新树大小小于当前值返回 ErrTreeSizeRegression，旧根与历史必须保留。
5. 树大小相同且根相同视为重复提交，返回已有记录且不新增历史；树大小相同但根不同判定等价性冲突，返回 ErrEquivocation，把请求里的模块路径置为冻结，冲突冻结计数加一。
6. 树大小增长时，证明必须从当前根出发，按层级严格递增的顺序逐节点合并，最终结果必须等于新根；否则返回 ErrProofInvalid，当前根与缓存都不变。
7. 单次证明长度超过 MaxProofLength 返回 ErrProofTooLong；证明节点按树大小与层级缓存，同一键出现不同哈希返回 ErrProofConflict；缓存条目超过 MaxProofNodes 返回 ErrProofBudget。
8. 证明与缓存必须整体提交：要么新根进入历史、节点进入缓存，要么全部回滚；新根生效前旧根先进入历史，历史条目超过 MaxHeadHistory 时丢弃最旧的。
9. VerifyModule 只在未冻结时工作；指定树大小没有对应的历史根返回 ErrHeadMissing，链路无法到达该根返回 ErrProofInvalid，命中缓存节点时 CacheHits 加一。
10. Freeze 与 Unfreeze 对空模块路径返回 ErrInvalidRequest，重复解冻返回 ErrNotFrozen；冻结只影响该模块路径，不得扩散到其他路径。
11. 快照保存签名者、历史树头、节点缓存、冻结标记与计数；恢复后当前根、历史、缓存与冻结状态必须一致，新的提交从恢复后的状态继续；空载荷或无法识别的载荷返回 ErrBadSnapshot 且状态不变。

另外三处边界需要自行判断：签名者集合轮换期间新旧树头如何各自验签；树大小相同、根也相同时与根不同时的判定边界；缓存缺少中间节点时证明靠哪些节点补全。

硬约束：当前根与节点缓存只能整体替换，一半成功即视为破坏；树大小只增不减，旧根在新根生效前不得丢失；树头更新与证明验证在同一步提交；证明缓存条目、树头历史与单次证明长度全部封顶。

请交回树大小相同但根不同时的错误值、冻结范围与冲突计数，树大小倒退后当前根与历史的取值，以及有效证明被接受后缓存条目数与命中次数的变化。

## 运行方式

```bash
go test ./...
```
