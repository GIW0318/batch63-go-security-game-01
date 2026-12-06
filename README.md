# batch63-go-safety-auth-07

模块路径：`gsb/batch63-go-safety-auth-07`
包名：`task`
实现文件：`kerberos_armor_channel.go`
用例目录：`tests/`

## 题面

预认证通道上线后出现两类异常：不带装甲凭据的预认证消息仍然被接受，弱封装类型被当成兼容回退继续握手；凭据换代之后，旧通道里的消息还能推进预认证步序。链路记录只显示预认证完成，看不出消息是否真的在装甲通道内、封装强度是否达到下限。通道密钥一旦派生就应与凭据代际绑定，代际变化后旧密钥不能继续使用。需要在模块 `gsb/batch63-go-safety-auth-07` 的文件 `kerberos_armor_channel.go` 中实现包名 `task`、核心类型 `KerberosArmorChannel` 的装甲通道管理：装甲凭据登记、通道建立、预认证步序、凭据换代与通道关闭。

公开接口：NewKerberosArmorChannel(cfg ArmorConfig) *KerberosArmorChannel；Config() ArmorConfig；SetNow(now time.Time)；RegisterCredential(cred ArmorCredential) error；OpenChannel(credentialID, enctype string) (ArmorChannel, error)；PreAuthenticate(channelID string, msg PreAuthMessage) (PreAuthResult, error)；RotateCredential(credentialID string) (ArmorCredential, error)；ChannelInfo(channelID string) (ArmorChannel, bool)；CloseChannel(channelID string) error；Stats() ArmorStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 装甲凭据登记要求标识非空且到期时刻有效，否则返回 ErrInvalidRequest；重复标识返回 ErrCredentialExists；登记后的代际从 1 开始。
2. 凭据标识为空返回 ErrInvalidRequest；建立通道要求凭据已登记且未过期，未知凭据返回 ErrCredentialNotFound，已过期返回 ErrCredentialExpired。
3. 封装类型必须来自登记的有序集合，未登记返回 ErrEnctypeNotRegistered；弱于下限返回 ErrEnctypeTooWeak，不得以下限之下作为回退。
4. 同一凭据同一封装只保留一个通道；重复建立返回同一通道编号与同一通道密钥，通道记录带建立时刻，换成另一个封装返回 ErrChannelConflict。
5. 通道建立前不得接受任何预认证消息；未知通道返回 ErrChannelNotFound，已关闭返回 ErrChannelClosed。
6. 预认证消息必须带装甲封装，缺失返回 ErrUnarmoredMessage；消息封装必须等于通道封装，不一致返回 ErrEnctypeDowngrade。
7. 发起方声称不支持装甲时不得自动切换到无装甲流程，整条交换按失败处理。
8. 步序从 1 开始逐条加一，跳号或重复返回 ErrSequenceOutOfOrder；步数超过上限返回 ErrStepBudget；完成标记为真时返回已完成步数与派生的会话密钥。
9. 通道内消息的完整性核对失败必须终止整条交换，后续消息按通道失败拒绝，不能只丢弃该条。
10. 凭据换代后旧通道立即失效并返回 ErrChannelStale；新通道使用新代际与新通道密钥；关闭未知通道返回 ErrChannelNotFound，关闭后再次关闭或再发消息都返回 ErrChannelClosed。
11. 装甲凭据过期后仍到达的通道消息必须按代际失效拒绝；快照保留凭据代际、通道状态、步序与完成标记，恢复后不得复活旧代际通道；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变；统计返回凭据数、通道数、开启通道数、已接受消息数、拒绝数与完成数。

硬约束：通道建立与通道密钥派生必须原子可见，并发建立同一凭据同一封装只能得到一个通道（并发/原子）；凭据代际单调递增，旧代际通道不得因任何路径恢复（顺序/幂等）；预认证步数有硬上限，越界失败关闭（上限/预算）；快照往返保留代际与步序，恢复后不得回到旧密钥（快照/恢复）；通道密钥只由凭据、代际与封装决定，同一组合在任何调用顺序下都必须稳定（确定性）。

请交回无装甲预认证与弱封装回退的拒绝结论、凭据换代前后通道密钥的差异，以及完成交换时的步数。

## 运行方式

```bash
go test ./...
```
