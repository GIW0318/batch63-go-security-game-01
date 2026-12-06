# batch63-go-safety-net-01

模块路径：`gsb/batch63-go-safety-net-01`
包名：`task`
实现文件：`encrypted_hello_config_gate.go`
用例目录：`tests/`

## 题面

加密问候的握手会话上线后出现了三类异常：外层问候里直接出现了内部服务真名，未授权方从被动流量就能读出内层目标；配置代际更新后，旧代际的问候仍被解密并把内层名称交给证书选择；配置不匹配时连接既不给出可用配置也不明确失败，应用数据仍然继续发送。需要在模块 `gsb/batch63-go-safety-net-01` 的文件 `encrypted_hello_config_gate.go` 中实现包名 `task`、核心类型 `EncryptedHelloConfigGate` 的配置门禁：登记配置代际、构造外层问候、接收外层问候、回传候选配置、控制应用数据放行。

公开接口：NewEncryptedHelloConfigGate() *EncryptedHelloConfigGate；Config(gen int) (HelloConfig, bool)；Configs() []HelloConfig；ActiveGeneration() int；RegisterConfig(cfg HelloConfig) error；BuildOuterHello(generations []int) (OuterHello, error)；AcceptOuterHello(h OuterHello) (HelloResult, error)；AcceptCandidateHello(h OuterHello) (HelloResult, error)；ApplicationData() error；State() string；Stats() HelloStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 配置必须带非空公共名称、非空内层名称、正整数代际和至少 16 字节的密钥；任一不满足返回 ErrInvalidConfig。
2. 同一代际重复登记返回 ErrConfigExists；公共名称已被其他代际占用返回 ErrPublicNameTaken；新代际必须严格大于当前活动代际，否则返回 ErrStaleConfig。
3. Config 只返回登记过的代际；Configs 按代际升序返回；ActiveGeneration 返回当前活动代际，未登记任何配置时返回 0。
4. BuildOuterHello 只接受已登记代际，代际列表为空返回 ErrInvalidConfig，未知代际返回 ErrConfigNotFound；外层问候的公共名称取列表中最高代际的公共名称。
5. 外层问候只能携带公共名称与按代际封装的密文块；公共名称与其后的封装块都不得出现内层明文，内层名称只能存在于可解密的封装块中。
6. AcceptOuterHello 在空闲期接收问候；公共名称未登记时返回 ErrUnknownPublicName 并进入 rejected，不得回显任何内层名称。
7. 接收时按代际从高到低尝试解密封装块，取代际最高且可解密的块作为唯一候选；该块属于活动代际时完成握手，属于已退役代际时只进入候选回传；解密出的内层名称还要再核对一次登记合法性，未登记的名称不得进入证书选择。
8. 只有已退役代际的块可解密时，进入 candidate_sent 并只返回活动代际组成的候选集合；此时不得返回内层名称，也不得放行应用数据。
9. AcceptCandidateHello 只允许在 candidate_sent 阶段调用一次；候选代际仍不匹配时必须直接失败并进入 rejected，不得再次返回候选集合。
10. 所有封装块都无法通过校验时返回 ErrDecryptFailed 并进入 rejected；空块列表按同样方式处理。
11. ApplicationData 只在 accepted 阶段返回 nil；空闲或 candidate_sent 阶段返回 ErrHandshakeIncomplete，rejected 阶段返回 ErrHandshakeClosed。
12. 快照必须保留全部配置代际、活动代际、当前阶段与统计；恢复后下一次登记的新代际必须继续大于恢复出的活动代际，恢复出的会话阶段必须保持原样；Restore 遇到空载荷、非法 JSON 或活动代际不存在时返回 ErrBadSnapshot 且现有内容不变。

硬约束：同一连接的并发接收必须原子，只能产生一次 accepted 迁移，其余并发调用返回 ErrHandshakeComplete 且接受计数不重复（并发/原子）；公共名称、内层名称与代际必须随快照往返，恢复后不得改回恢复前的旧代际（快照/恢复）；代际只能递增，低代际不得被接受，候选集合只能包含活动代际（顺序/上限）；同一组输入构造出的封装块必须完全一致（确定性）。

请交回外层问候中公共名称与内层名称的出现位置、旧代际问候得到的候选集合，以及并发接收后的接受计数。

## 运行方式

```bash
go test ./...
```
