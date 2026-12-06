# batch63-go-safety-sys-03

模块路径：`gsb/batch63-go-safety-sys-03`
包名：`task`
实现文件：`pipe_page_budget_authorizer.go`
用例目录：`tests/`

## 题面

一个长期运行的数据通道在扩容后突然拒绝写入，核对发现页上限已经提高，但该用户的页配额仍按旧值记账；另一次是把页上限缩回默认值时，通道里还压着未读数据，结果上限被改小、数据被截断。还有调用者并非通道属主却成功改了上限，把配额算到了别人头上。需要在模块 gsb/batch63-go-safety-sys-03 的文件 pipe_page_budget_authorizer.go 中实现包名 task、核心类型 PipePageBudgetAuthorizer 的页上限授权器，负责调用者权限裁决、通道间页配额隔离、通道页上限、硬上限、每用户页配额与并发写入的串行裁决。

公开接口：NewPipePageBudgetAuthorizer(cfg PipeBudgetConfig) *PipePageBudgetAuthorizer；Config() PipeBudgetConfig；Open(pipeID, ownerID string) (PipeInfo, error)；RequestPages(req PageRequest) (PipeInfo, error)；Write(pipeID string, pages int) (int, error)；Read(pipeID string, pages int) (int, error)；CloseEnd(pipeID string, end PipeEnd) error；Lookup(pipeID string) (PipeInfo, bool)；Quota(userID string) (PipeQuota, bool)；Stats() PipeBudgetStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

故障与边界：
1. 打开通道要求通道标识与属主标识非空，重复标识返回 ErrPipeExists，通道数达到上限返回 ErrPipeLimit；新通道页上限取默认值，并从属主配额中扣除相同页数。
2. 每用户配额不足时打开返回 ErrQuotaExceeded，且不创建通道、不扣配额；配额查询返回已用页数、配额上限与超额页数。
3. 扩容请求的目标页数必须大于零且不超过硬上限，超过硬上限返回 ErrHardLimitExceeded，页上限与配额记账都不变。
4. 非特权调用者必须是通道属主，否则返回 ErrNotOwner；属主扩容所需增量超过剩余配额时返回 ErrQuotaExceeded，页上限与记账同样不变。
5. 特权调用者可以突破每用户配额，但不得超过硬上限；突破部分记入该用户的超额页数，配额查询必须如实反映。
6. 缩容只在缓冲数据量不超过目标页数时允许，否则返回 ErrDataAboveTarget，页上限保持原值且不退还配额。
7. 缩容判定必须先读取稳定数据量再决定是否变更，页上限变更与配额退还在同一临界区提交；并发写入不得看到变更一半的页上限与配额记账。
8. 写入按当前页上限与已缓冲页数计算可接受页数并返回实际接受页数；空间不足时返回已接受数量与 ErrPipeFull，不得让缓冲超过页上限。
9. 读取按请求页数从缓冲中取出并返回实际页数；请求页数非正返回 ErrInvalidRequest；读取不改变页上限与配额。
10. 通道两端分别关闭，重复关闭同一端视为成功；两端都关闭后通道立即释放，已扣配额按属主退还一次，之后查询返回不存在。
11. 快照保留页上限、硬上限、缓冲页数、两端状态、每用户已用与超额页数；恢复后扩容缩容从原值继续，空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变；统计返回通道数、已用页数、拒绝次数与已释放通道数。

硬约束：页上限变更与配额记账在同一临界区提交（并发/原子）；缩容必须基于临界区内读取的稳定数据量再决定（顺序）；单通道硬上限与每用户页配额同时封顶（上限/预算）。

请交回一次扩容被配额拒绝前后的页上限与配额值、一次缩容被缓冲数据拒绝的返回值，以及两端关闭后配额归还的页数。

## 运行方式

```bash
go test ./...
```
