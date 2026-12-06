# batch63-go-safety-other-03

模块路径：`gsb/batch63-go-safety-other-03`
包名：`task`
实现文件：`biometric_template_revoker.go`
用例目录：`tests/`

## 题面

生物特征核验服务更换变换参数后，旧模板仍能命中，撤销过的指纹在新一轮注册里又被当成有效模板；同一名用户在两个接入应用里注册后，模板被跨应用比较并给出了相似度，而两个应用使用的变换参数并不相同。需要在模块 gsb/batch63-go-safety-other-03 的文件 biometric_template_revoker.go 中实现包名 task、核心类型 BiometricTemplateRevoker 的可撤销模板组件，只保存投影结果与参数标识，撤销时推进代际并让旧模板立即失效。

公开接口：NewBiometricTemplateRevoker(cfg BiometricConfig) *BiometricTemplateRevoker；Config() BiometricConfig；Enroll(subjectID, application string, feature []int) (BiometricTemplate, error)；Revoke(subjectID, application string) (int, error)；Template(templateID string) (BiometricTemplate, bool)；Subject(subjectID, application string) (SubjectStatus, error)；Match(req MatchRequest) (MatchResult, error)；MatchSubject(subjectID, application string, probe []int) (MatchResult, error)；Stats() BiometricStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 注册时主体标识、应用标识与特征向量都必须非空，特征维度不得超过 MaxParamLength；注册成功后模板处于活动状态，代数从 1 开始。
2. 每个主体在每个应用内按代际生成变换参数，模板只保存投影结果与参数标识，不保存原始特征；同一代际内重复注册得到相同参数标识与不同模板标识。
3. 每主体在当前代际的活动模板数受 MaxTemplatesPerSubject 限制，达到上限返回 ErrTemplateLimit 且不写入；已撤销模板不占当前代际名额。
4. 不同应用使用不同变换参数，同一主体在两个应用得到不同参数标识；跨应用模板不可互比。
5. Revoke 推进主体在当前应用的模板代际并返回新代际，旧代际全部模板立即置为已撤销；撤销必须先于新代际注册生效。
6. 未注册的主体或空标识执行撤销返回对应错误；新代际注册使用新参数，旧模板不能通过重新注册恢复。
7. 匹配前先校验模板存在、模板属于请求应用、参数标识一致与探针维度；任一不符返回对应错误且不返回相似度。
8. 已撤销代际的模板参与匹配一律以 ErrTemplateRevoked 拒绝，结果中的相似度必须为零。
9. 匹配在投影域进行，相似度按逐位接近的比例折算为万分比并给出上下界区间；区间下界达到 AcceptThreshold 才接受，否则以低于阈值拒绝。
10. 同一主体的多个活动模板只按各自结果比较，不得把不同代际或不同应用的分数合并；匹配候选数受 MaxCandidates 限制。
11. 统计给出主体数、模板数、活动数、已撤销数、匹配次数、接受数与拒绝数；撤销不减少历史模板计数。
12. 并发注册同一主体时，活动模板数不得超过上限，且同一代际的参数标识保持一致；快照保留代际、模板、参数标识与统计，恢复拒绝损坏载荷并保持原状态。

硬约束：模板写入与代际登记必须在同一步完成，不能出现模板已可见而代际未登记（原子性）；撤销必须先使旧代际失效再允许新代际注册，旧模板不得在撤销后被重新读为活动（顺序）；每主体模板数、变换参数长度与匹配候选数都必须封顶，超限失败关闭（上限/预算）。

验收：交回一次注册、一次撤销与一次重新注册前后的模板状态和代际号，以及跨应用与已撤销模板两类拒绝的错误与相似度取值；随附检查必须全绿，不许改检查或按固定输入写死；实现只允许标准库，并发注册与快照往返请自行回归。

## 运行方式

```bash
go test ./...
```
