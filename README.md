# batch63-go-safety-auth-10

模块路径：`gsb/batch63-go-safety-auth-10`
包名：`task`
实现文件：`saml_proxy_restriction_ledger.go`
用例目录：`tests/`

## 题面

代理转交的断言在跨服务传递时出现异常：代理计数为 1 的断言被连续转交两次，第二次仍然通过；下一跳不在允许受众里也被放行；受众集合在转交过程中被扩大。记录里只剩最后一跳，看不出计数是否逐跳递减、受众是否越界。代理许可是断言的一部分，转交方无权改写计数或受众。跨服务传递依赖每一跳的自我约束，任何一跳放松都会让下游失去判断依据。需要在模块 `gsb/batch63-go-safety-auth-10` 的文件 `saml_proxy_restriction_ledger.go` 中实现包名 `task`、核心类型 `SamlProxyRestrictionLedger` 的断言代理许可记录：受众登记、断言接收、逐跳转交、链追溯与撤销。

公开接口：NewSamlProxyRestrictionLedger(cfg ProxyConfig) *SamlProxyRestrictionLedger；Config() ProxyConfig；RegisterAudience(audienceID string) error；Admit(assertion Assertion) (ProxyPermit, error)；Forward(assertionID, nextAudience string) (ProxyPermit, error)；Permit(assertionID string) (ProxyPermit, bool)；Chain(assertionID string) ([]string, error)；Revoke(assertionID string) error；Stats() ProxyStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 受众登记要求标识非空，否则返回 ErrInvalidRequest；重复登记返回 ErrAudienceExists。
2. 接收断言要求断言标识与签发者非空、受众表无重复，否则返回 ErrInvalidRequest；重复断言标识返回 ErrAssertionExists；受众表含未登记受众返回 ErrAudienceNotFound。
3. 受众表为空或缺少代理计数的断言记为不可转交，剩余计数按 0 处理，接收本身不报错，也不得按任意受众或无限计数放行。
4. 转交要求断言已接收，未知断言返回 ErrAssertionNotFound，已撤销返回 ErrAssertionRevoked。
5. 每次转交只把剩余计数减一，减后不得为负；成功转交把下一跳追加到转交链；链长超过 MaxForwardDepth 返回 ErrDepthBudget；同一跳重复出现按环处理，不得重复计数。
6. 下一跳必须在许可的受众表内，越界返回 ErrAudienceOutOfScope，剩余计数与转交链都不变。
7. 转交链出现环时，即下一跳已在链中，返回 ErrProxyCycle，计数不变。
8. 剩余计数为零时再次转交必须拒绝，不能按零次放行。
9. 撤销把许可标为已撤销；未知断言返回 ErrAssertionNotFound，重复撤销返回 ErrAssertionRevoked；撤销后查询仍能看到记录但标记已撤销；撤销不改变剩余计数与转交链，只改变可转交标记。
10. 链查询返回签发者加全部转交跳的有序列表，未知断言返回 ErrAssertionNotFound；统计返回断言数、可转交数、耗尽数、已撤销数、转交次数与拒绝次数；统计以当前许可状态为准，已撤销断言不计入可转交数。
11. 快照保留断言、剩余计数、受众表、转交链与撤销标记；恢复后已撤销与已耗尽的断言不得重新转交；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：每次转交的计数递减与跳记录必须原子完成，并发向同一跳转交只能成功一次（并发/原子）；计数只减不增，链只追加不回退（顺序/幂等）；转交链长度有硬上限，越界失败关闭（上限/预算）；快照往返保留计数、链与撤销标记，恢复后不得重放已撤销断言（快照/恢复）；同一断言的转交结果只由成功转交序列决定（确定性）。

请交回转交前后的剩余计数与链顺序、越界受众被拒绝时的计数状态，以及恢复后已撤销断言的转交结论。

## 运行方式

```bash
go test ./...
```
