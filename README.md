# batch63-go-safety-auth-02

模块路径：`gsb/batch63-go-safety-auth-02`
包名：`task`
实现文件：`ctap_capability_catalog.go`
用例目录：`tests/`

## 题面

认证器换代后，服务端的算法择优策略仍拿换代前的算法与扩展组合发命令；目录没有声明的扩展被自动补齐后放行；消息长度超过认证器自报上限的组合仍然被选中。需要在模块 gsb/batch63-go-safety-auth-02 的文件 ctap_capability_catalog.go 中，实现包名 task、核心类型 CtapCapabilityCatalog 的认证器能力目录：登记、换代、能力查询、版本支持、算法择优、代际校验、统计、快照与恢复。

公开接口：NewCtapCapabilityCatalog(cfg CapabilityConfig) *CtapCapabilityCatalog；Config() CapabilityConfig；Register(authenticatorID string, caps AuthenticatorCapabilities) (int, error)；Rotate(authenticatorID string, caps AuthenticatorCapabilities) (int, error)；Generation(authenticatorID string) (int, error)；Capabilities(authenticatorID string) (AuthenticatorCapabilities, error)；AdvertisesVersion(authenticatorID, version string) (bool, error)；Select(authenticatorID string, req SelectionRequest) (Selection, error)；Validate(selection Selection) error；MaxMessageSize(authenticatorID string) (int, error)；Stats() CatalogStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 认证器标识去掉空白后必须非空；版本为空、算法集合为空或自报最大消息长度不大于零的能力一律返回 ErrInvalidRequest。
2. 首次登记成功返回代际 1，重复登记返回 ErrAlreadyRegistered；未登记的认证器查询代际、能力、版本支持或消息上限都返回 ErrNotRegistered。
3. Rotate 只对已登记认证器生效，未登记返回 ErrNotRegistered；新能力必须先按登记规则校验，校验失败返回 ErrInvalidRequest 且代际与旧能力都不变。
4. 换代把代际加一并用新能力整体替换旧能力，代际只增不减；Capabilities 返回新能力的副本，调用方修改返回的切片不影响目录。
5. 选择必须按请求给出的首选算法顺序逐个查找，取第一个出现在目录中的算法，并返回它在目录中的位置；请求的首选算法为空返回 ErrInvalidRequest。
6. 首选算法在目录里一个都不存在时返回 ErrAlgorithmUnavailable；不得用任何默认算法补齐。
7. 请求要求的扩展必须全部出现在目录自报的扩展集合里；目录没有声明的扩展必须视为不支持，不得按调用方偏好假定支持。
8. 同一算法在目录里出现多个编码时，按目录顺序取第一个可用项，不得跳过前面的编码。
9. 消息长度必须为正；有效上限取认证器自报长度与全局上限中较小的那个，全局上限不大于零表示不设全局上限；超过有效上限返回 ErrMessageTooLong。
10. 选择结果记录创建时的代际；Validate 要求选择所属认证器已登记且代际等于当前代际，否则分别返回 ErrNotRegistered 与 ErrGenerationMismatch；换代期间已经发出的命令按选择上记录的能力判定，不得混用换代后的能力。
11. AdvertisesVersion 只做版本字符串的精确比较，大小写不同视为不同版本；MaxMessageSize 返回有效上限。
12. 快照必须保留全局上限、每个认证器的能力、代际与代际连续性，恢复后下一次换代必须从恢复的代际继续递增；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有目录不变；Stats 返回认证器数、算法条目数、扩展条目数与最高代际。

硬约束：只能从目录自报的算法与扩展中选取，缺省补齐一律拒绝（资格约束/失败关闭）；代际单调推进，旧代际的选择不能用于新命令（顺序/幂等）；消息长度是硬上限，选择结果的编码长度超过即拒绝（上限/预算）；快照与恢复必须保持代际连续（快照/恢复）。

请交回首选顺序与目录顺序不一致时的选中项及目录位置、消息长度刚好等于和超过有效上限两种结果，以及换代前后同一选择对象的校验结论。

## 运行方式

```bash
go test ./...
```
