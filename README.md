# batch63-go-safety-net-06

模块路径：`gsb/batch63-go-safety-net-06`
包名：`task`
实现文件：`ssh_forward_admission.go`
用例目录：`tests/`

## 题面

一批跳板会话在一次策略调整后出现多处越界：直接转发对回环地址目标一律放行，绕过了目标白名单；反向转发的绑定地址写成通配形式也被接受，监听因此可以挂到任意网卡；还有请求复用其他会话的通道标识，来源身份与通道所属会话不一致也未被拦下。同一条请求被重复提交时又占用多个通道名额，正常转发因名额耗尽被拒。需要在模块 `gsb/batch63-go-safety-net-06` 的文件 `ssh_forward_admission.go` 中实现包名 `task`、核心类型 `SshForwardAdmission` 的转发准入：会话与来源身份登记、两类目标白名单、绑定地址集合、请求核对、通道关闭与统计。

公开接口：NewSshForwardAdmission(policy ForwardPolicy) *SshForwardAdmission；Policy() ForwardPolicy；OpenSession(sessionID, identity string) error；CloseSession(sessionID string) error；AllowDirectTarget(host string, port int) error；AllowReverseTarget(host string, port int) error；AllowBindAddress(addr string, port int) error；Admit(req ForwardRequest) (AdmissionDecision, error)；Channel(channelID string) (ChannelInfo, bool)；CloseChannel(channelID string) error；Stats() ForwardStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 会话标识与来源身份必须非空；重复登记同一会话返回 ErrSessionExists，未知或已关闭会话上的请求返回 ErrSessionNotFound。
2. 请求的通道标识、方向与来源身份必须非空，方向只能是直接转发或反向转发，否则返回 ErrInvalidRequest。
3. 直接转发只核对目标主机与端口是否命中直接目标白名单，绑定地址字段不参与判定；未命中返回 ErrTargetNotAllowed。目标是主机回环地址时同样必须命中白名单，不能因为地址特殊而直接放行。
4. 反向转发必须同时命中绑定地址集合与反向目标白名单；绑定地址或端口未登记返回 ErrBindNotAllowed，目标未命中返回 ErrTargetNotAllowed。登记端口为零表示由系统指定，只与零端口的请求匹配，不能视为任意端口。
5. 绑定地址集合不接受通配地址，空串、0.0.0.0、双冒号与星号在登记时返回 ErrWildcardBind；直接目标白名单不得用于反向转发，反向目标白名单也不得用于直接转发。
6. 请求的来源身份必须与通道所属会话的登记身份一致，不一致返回 ErrIdentityMismatch；同一通道标识已属于另一会话时返回 ErrChannelConflict。
7. 通道一旦放行即绑定其方向、目标与所属会话；同一会话以同一通道标识提交相同请求时返回同一判定，并且不重复占用名额。
8. 同一通道标识提交不同目标或不同方向时返回 ErrChannelConflict，原通道保持可用。
9. 每条会话的活动通道数受 MaxChannelsPerSession 限制，达到上限返回 ErrChannelBudget，不创建通道也不改变放行与拒绝统计；非正上限表示不限制。
10. CloseChannel 关闭已放行通道并释放名额，未知通道返回 ErrChannelNotFound，已关闭通道再次关闭返回 ErrChannelClosed；已关闭通道的标识不得再用于新的准入请求。
11. CloseSession 关闭该会话全部活动通道，之后该会话上的请求返回 ErrSessionNotFound；其他会话的通道不受影响。
12. Stats 返回会话数、活动通道数、已关闭通道数、放行次数与拒绝次数；快照必须保留会话身份、两类白名单、绑定集合以及活动与已关闭通道记录，恢复后名额只统计活动通道。

硬约束：同一通道标识的并发提交只能产生一个放行结果并占用一个名额（并发/原子）；会话身份、白名单、绑定集合与通道记录必须随快照往返，恢复后拒绝记录与名额保持一致（快照/恢复）；活动通道按会话计数，达到上限必须失败关闭（上限/预算）；同一会话同一请求的重复提交必须返回同一判定，不得因提交次数改变名额或统计（幂等/顺序）。

请交回：回环目标经白名单判定后的结论、单会话通道达到上限后的放行与拒绝计数，以及快照往返后已关闭通道标识的可用性结论。

## 运行方式

```bash
go test ./...
```
