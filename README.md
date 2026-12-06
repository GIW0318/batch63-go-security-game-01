# batch63-go-safety-net-03

模块路径：`gsb/batch63-go-safety-net-03`
包名：`task`
实现文件：`credssp_public_key_binding.go`
用例目录：`tests/`

## 题面

远程桌面的外层协商在三个场景失败：服务端公钥被替换后，发起方仍然用旧公钥算出的绑定值完成认证；服务端只回传了公钥却没有出示持有私钥的证明，外层协商仍然继续到凭据提交；协商版本从登记集合之外被接受，低版本被当作可用路径。需要在模块 `gsb/batch63-go-safety-net-03` 的文件 `credssp_public_key_binding.go` 中实现包名 `task`、核心类型 `CredsspPublicKeyBinding` 的公钥绑定：登记协商版本、计算绑定值、生成与核验私钥证明、控制凭据提交。

公开接口：NewCredsspPublicKeyBinding(cfg BindingConfig) *CredsspPublicKeyBinding；Config() BindingConfig；Start(version int, serverPublicKey, clientNonce, serverNonce []byte) error；Binding() ([]byte, error)；Prove(privateKey ed25519.PrivateKey) (BindingProof, error)；VerifyProof(proof BindingProof) error；SubmitCredential() error；Phase() string；Stats() BindingStats；Snapshot() ([]byte, error)；Restore(data []byte) error；Reset() error。

需要落地的行为：
1. Start 只接受 SupportedVersions 中登记的版本；版本不在集合内返回 ErrVersionUnsupported，低版本不得被自动选为替代。
2. 服务端公钥必须恰好 32 字节；两个随机数都必须非空、不超过 MaxNonceBytes 且彼此不同，否则返回 ErrInvalidRequest。
3. 绑定值由版本、服务端公钥摘要、发起方随机数与服务端随机数四者共同决定，长度固定 32 字节；这四个输入任一变化都必须产生不同的绑定值。
4. 服务端公钥摘要与协商版本必须同时参与绑定值；公钥相同而版本不同时绑定值必须不同，只包含公钥或只包含版本的绑定值不得被接受。
5. Prove 使用与服务端公钥对应的私钥对绑定值签名，返回的证明同时携带版本、绑定值与签名；私钥与服务端公钥不匹配返回 ErrProofInvalid。
6. VerifyProof 先比对版本与绑定值，再核对签名；版本不同或绑定值不同返回 ErrBindingMismatch，签名无效返回 ErrProofInvalid。
7. 绑定值或签名核验失败后阶段变为 terminated，不得再提交任何凭据材料；成功核验后阶段为 proof_verified。
8. 服务端必须出示持有私钥的证明；只转发公钥、无法出示有效签名时不得进入凭据提交阶段，不能只比对公钥是否一致。
9. SubmitCredential 只在 proof_verified 阶段成功并进入 credential_submitted；其他阶段返回 ErrCredentialBlocked，重复提交同样被拒绝。
10. Binding 在 Start 之前返回 ErrNoBinding；VerifyProof 在 Start 之前同样返回 ErrNoBinding；Prove 在 Start 之前返回 ErrNoBinding。
11. Reset 清空绑定上下文与统计并回到 idle；重置后重新 Start 视为一次全新协商，此前的证明不得继续使用；Config 返回构造时的版本集合与随机数上限。
12. 快照必须保留版本、公钥、两个随机数、绑定值、阶段与统计；Restore 遇到空载荷、非法 JSON、版本不受支持或字段长度不符返回 ErrBadSnapshot 且现有状态不变。

硬约束：同一实例上的并发 VerifyProof 必须原子，只能有一次进入 proof_verified，其余并发调用不得重复增加核验计数（并发/原子）；阶段迁移只允许 idle 到 binding_computed 到 proof_verified 到 credential_submitted，或任意前态到 terminated，不得回退（顺序）；绑定值与证明必须随快照往返，恢复后提交凭据仍使用恢复出的绑定值（快照/恢复）；随机数与版本必须参与绑定值，同一输入必须得到同一 32 字节结果（确定性）。

请交回绑定值的输入组成、伪造签名与错误绑定值分别得到的阶段，以及快照恢复后凭据提交的结果。

## 运行方式

```bash
go test ./...
```
