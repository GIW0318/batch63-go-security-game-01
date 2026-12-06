# batch63-go-safety-sys-12

模块路径：`gsb/batch63-go-safety-sys-12`
包名：`task`
实现文件：`dbus_name_policy_arbiter.go`
用例目录：`tests/`

## 题面

同一总线上，名称已有归属，按名称发出的调用却被投给上一任归属者；一次调用同时命中拒绝与允许规则时被放行；归属转移后，转移前登记的待处理调用仍被投递。名称归属、五元组规则与调用裁决需要收拢到一个模块，范围是 gsb/batch63-go-safety-sys-12 的 dbus_name_policy_arbiter.go，包名 task，核心类型 DbusNamePolicyArbiter，负责名称状态与归属代际、策略规则登记、激活与调用裁决、待处理序列以及快照恢复。

公开接口：NewDbusNamePolicyArbiter(cfg ArbiterConfig) *DbusNamePolicyArbiter；Config() ArbiterConfig；AddRule(rule PolicyRule) (int, error)；Rules() []PolicyRule；Activate(name, credential string) (Activation, error)；ConfirmActivation(name string) (NameOwnership, error)；TransferName(name, newOwner string) (NameOwnership, error)；ReleaseName(name string) (int, error)；LookupName(name string) (NameOwnership, bool)；RequestCall(req CallRequest) (CallOutcome, error)；DeliverNext() (Delivery, bool)；Stats() ArbiterStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 名称与凭据必须非空；五元组里接收者必填，发送者、接口、方法、路径为空表示通配；字段超过 MaxFieldLength 返回 ErrFieldTooLong，规则数超过 MaxRules 返回 ErrRuleBudget。
2. 规则类别只接受 call、eavesdrop、activation；eavesdrop 与 activation 的发送者不允许通配，登记时返回 ErrInvalidRequest；相同五元组与类别重复登记返回 ErrRuleExists，登记返回从 0 开始的下标，Rules 返回规则副本。
3. 名称有未归属、待激活、已归属三态；Activate 只对未归属名称生效，已归属返回 ErrNameOwned，待激活返回 ErrActivationPending；ConfirmActivation 只对待激活名称生效，其余返回 ErrNotPending。
4. 激活只按 activation 规则裁决：任一匹配的拒绝规则返回 ErrActivationDenied；没有匹配的允许规则同样拒绝，激活默认不放行；成功后名称为待激活并返回代号 1 的激活记录，凭据成为后续归属者。
5. 普通调用只对已归属名称处理：未归属与待激活返回 ErrNameNotOwned，并发到达也不读取策略规则，也不分配调用编号。
6. RequestCall 要求发送者、接收者、接口、方法与路径都非空，类别只接受 call 与 eavesdrop；拒绝规则先生效，返回 ErrCallDenied；没有拒绝规则时仍须存在匹配的允许规则，否则拒绝。
7. 通过裁决的调用分配从 1 递增的编号并进入待处理序列，记录当时的名称代号与归属者；每个名称的待处理调用数受 MaxPendingCalls 限制，超限返回 ErrPendingBudget；被拒请求只累加拒绝计数，不占编号、不进序列。
8. DeliverNext 按登记顺序取最早一条；记录的名称代号已不是当前代号时计入失效并跳过、不产生投递；序列为空或只剩失效记录时返回 false。
9. TransferName 要求名称已归属且新归属者不同于当前归属者，相同返回 ErrSameOwner；转移把代号加一，旧代号下的待处理调用全部失效。
10. ReleaseName 把已归属或待激活名称清回未归属并清零代号，返回失效的待处理调用数；名称本未归属返回 ErrNameNotOwned。
11. 调用裁决在登记时刻确定，之后新增规则只影响新调用，不得改变已进入待处理序列的记录；同一发送者同时命中拒绝与允许规则时拒绝始终优先。
12. Stats 返回名称数、已归属名称数、待处理调用数、已投递、已拒绝、已失效与规则数；Snapshot 与 Restore 保留规则表、名称状态与代号、待处理序列、下一个调用编号、计数与上限配置，Restore 对空载荷或无法识别的载荷返回 ErrBadSnapshot 且状态不变。

硬约束：名称代号推进与旧代号待处理调用的失效必须在同一临界区内完成，并发转移与投递不得跨代号（并发/原子）；拒绝规则优先于允许规则，裁决结果不得被之后登记的规则放宽（顺序）；规则条数、每名称待处理调用数与五元组字段长度都按上限失败关闭（上限/预算）；名称状态、代号与待处理序列必须随快照往返，恢复后不得回到旧代号（快照/恢复）。

请交回归属转移前后的名称代号、被拒调用与待处理序列的对照，以及快照恢复后第一条可投递调用的编号。

## 运行方式

```bash
go test ./...
```
