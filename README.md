# batch63-go-safety-auth-14

模块路径：`gsb/batch63-go-safety-auth-14`
包名：`task`
实现文件：`federation_trust_mark_registry.go`
用例目录：`tests/`

## 题面

联邦信任标记在核验时先读状态再查签发者授权，导致越权签发的标记只要状态写着可用就被接受；标记到期后仍沿用上一次状态查询结果；同一标记标识换一个签发者签发后，旧记录被新记录覆盖。结果是上游无法确认一份标记到底由谁签发、是否仍在有效期内，也无法阻止没有授权的签发者把标记塞进信任链。

需要在模块 `gsb/batch63-go-safety-auth-14` 的文件 `federation_trust_mark_registry.go` 中实现包名 `task`、核心类型 `FederationTrustMarkRegistry` 的信任标记登记：登记签发者授权、按主体范围签发标记、维护状态记录、按逻辑步核验、撤销授权与快照。

公开接口：NewFederationTrustMarkRegistry(cfg RegistryConfig) *FederationTrustMarkRegistry；Config() RegistryConfig；AuthorizeIssuer(issuer, markPrefix string) error；WithdrawIssuerGrant(issuer, markPrefix string) error；Issue(mark TrustMark, atStep int) error；Verify(markID, issuer, subject string, atStep int) (TrustMark, error)；PublishStatus(markID, issuer, state string) error；Status(markID, issuer string) (string, bool)；Stats() RegistryStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 授权签发者时签发者与前缀都必须非空；授权前缀按段覆盖标记标识，标记标识等于前缀或以“前缀加一点”开头才算被覆盖，仅有相同字符开头不算。
2. 同一签发者与同一前缀重复授权返回 ErrGrantExists；撤销不存在的授权返回 ErrGrantNotFound；撤销后该签发者此前签发的标记一律核验失败。
3. 签发时标记标识、签发者、主体、状态地址都必须非空，到期步必须大于签发步，否则返回 ErrInvalidRequest；签发者必须持有覆盖该标记标识的授权，否则返回 ErrIssuerUnauthorized。
4. 同一签发者对同一标记标识只能签发一份记录，重复签发返回 ErrMarkExists；每个签发者的标记数量受 MaxMarksPerIssuer 限制，非正值表示不限制，超出返回 ErrMarkBudget。
5. 同一标记标识可以由不同签发者分别签发，两份记录按键分别保存、分别核验，不能互相替代。
6. PublishStatus 只能为已签发的记录写入状态，未知记录返回 ErrMarkNotFound；状态只接受 valid 与 revoked，其他值返回 ErrInvalidRequest。
7. 状态记录按标记标识与签发者双键定位，Status 只返回该键下的状态；键不存在返回 false。
8. Verify 依次检查记录是否存在、签发者当前是否仍有覆盖授权、状态是否可用、是否到期、主体是否一致；任一环节失败即不可用，分别返回 ErrMarkNotFound、ErrIssuerUnauthorized、ErrMarkRevoked、ErrMarkExpired、ErrSubjectMismatch。
9. 状态查询不可达时必须按不可用处理，不得沿用上一次查询结果；本轮拿不到状态就返回 ErrStatusUnavailable，不能因为此前状态为 valid 而放行。
10. 到期按逻辑步判定：逻辑步不大于到期步时仍可用，超过到期步即返回 ErrMarkExpired，即使状态仍为 valid 也不能接受。
11. Stats 返回授权数、标记数、核验次数、接受次数与拒绝次数；快照必须保留授权、标记、状态记录与这些计数，恢复后同一标记的核验结论不变；Restore 收到空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：同一签发者对同一标记标识的并发签发只能有一个成功，其余必须返回 ErrMarkExists（并发/原子）；授权、标记、状态与计数必须随快照往返，恢复后不得丢失撤销结论（快照/恢复）；每个签发者的标记预算是硬上限，超出必须失败关闭（上限/预算）；核验顺序固定，任何环节失败都不得继续放行（确定性）。

请交回无授权签发、撤销授权、到期与状态为已撤销四种情况下的核验返回，同一标记标识由两个签发者分别签发时的独立结论，以及快照恢复前后的核验计数比对。

## 运行方式

```bash
go test ./...
```
