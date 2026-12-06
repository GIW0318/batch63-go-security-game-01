# batch63-go-safety-auth-04

模块路径：`gsb/batch63-go-safety-auth-04`
包名：`task`
实现文件：`cable_pairing_tunnel.go`
用例目录：`tests/`

## 题面

同一张二维码被第二台设备扫描后，隧道却把出示方悄悄换成了新的设备；扫描方在双方密钥确认完成前发出的数据被缓存并在确认后补发；隧道关闭后迟到的确认又让会话恢复可用。需要在模块 gsb/batch63-go-safety-auth-04 的文件 cable_pairing_tunnel.go 中，实现包名 task、核心类型 CablePairingTunnel 的跨设备配对隧道：二维码签发、扫描、双向密钥确认、开启、认证断言传输、关闭、到期清扫、统计、快照与恢复。

公开接口：NewCablePairingTunnel(cfg TunnelConfig) *CablePairingTunnel；Config() TunnelConfig；SetStep(step int)；Create(code, presenterKey string, ttlSteps int) (TunnelSession, error)；Scan(code, scannerKey string) (TunnelSession, error)；Confirm(tunnelID string, side TunnelSide, peerKey string) error；Open(tunnelID string) (TunnelSession, error)；Exchange(tunnelID string, payload []byte) (int, error)；Close(tunnelID string) error；Inspect(tunnelID string) (TunnelSession, bool)；Sweep() int；Stats() TunnelStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 二维码标识与出示方公钥都必须非空，否则返回 ErrInvalidRequest；有效步数为正且不超过配置的生命期上限，否则同样返回 ErrInvalidRequest。
2. 同一二维码标识只能签发一次，重复签发返回 ErrCodeExists；隧道标识就是二维码承载的标识，关闭或作废后该标识也不可复用。
3. Create 成功时阶段为 PhaseIssued，到期步等于当前逻辑步加有效步数；Inspect 对未知标识返回 false。
4. Scan 只接受 PhaseIssued 的会话；同一二维码第二次扫描必须返回 ErrTunnelAlreadyScanned，且原出示方与扫描方都保持不变，不得替换出示方。
5. 已超过当前逻辑步的会话在扫描、确认、开启与传输时一律返回 ErrTunnelExpired；到期判定优先于阶段判定。
6. 确认分出示方与扫描方两侧：出示方尚未扫描就确认返回 ErrNotScanned；未知一侧或未知隧道分别返回 ErrInvalidRequest 与 ErrTunnelNotFound。
7. 出示方确认扫描方公钥、扫描方确认出示方公钥；某一侧给出的公钥与会话登记值不一致时返回 ErrKeyMismatch 并终止整条会话，而不是只告警后继续。
8. 只有两侧确认都完成才进入 PhaseConfirmed；只完成一侧时 Open 返回 ErrNotConfirmed。
9. Open 把 PhaseConfirmed 推进到 PhaseOpen；只有 PhaseOpen 允许 Exchange，其他阶段返回 ErrTunnelNotOpen；空载荷返回 ErrInvalidRequest。
10. Exchange 返回本次实际送达的字节数与 nil，并把字节数累加进统计；扫描方在确认完成前发来的数据必须丢弃，不能先缓存后补确认。
11. Close 对未作废的任何阶段生效并进入 PhaseClosed，重复关闭视为成功；关闭后 Exchange 返回 ErrTunnelNotOpen；关闭后迟到的确认消息不得让会话复活。
12. 快照必须保留每个会话的标识、双方公钥、阶段、到期步与累计字节数，以及配置的生命期上限和当前逻辑步；恢复后的会话阶段与到期步必须与快照一致；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有会话不变；Stats 返回会话数、开启数、关闭数、作废数与累计字节数。

硬约束：同一二维码的并发扫描只能有一次成功，其余必须看到已扫描（并发/原子）；双方密钥确认必须双向完成，任一侧未确认不得传输任何断言数据（顺序/幂等）；配对会话按逻辑步到期，到期后隧道标识不可复用（上限/预算）；快照与恢复必须保持阶段、到期步与累计字节（快照/恢复）。

请交回同一二维码第二次扫描后的双方公钥与阶段、跳过一侧确认直接开启的结果，以及到期清扫前后的阶段与累计字节。

## 运行方式

```bash
go test ./...
```
