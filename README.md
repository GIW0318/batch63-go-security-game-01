# batch63-go-safety-vuln-08

模块路径：`gsb/batch63-go-safety-vuln-08`
包名：`task`
实现文件：`font_table_bounds_guard.go`
用例目录：`tests/`

## 题面

排版服务在加载一份字体后发生了越界读取：表目录里有两条记录互相覆盖，服务却按声明偏移直接取数据；另一份字体声明的解压后长度远大于实际输出，服务按声明长度占用并继续解析；还有复合字形引用了尚未通过边界检查的字形，轮廓展开时读到了别的表区间。范围是 gsb/batch63-go-safety-vuln-08 的 font_table_bounds_guard.go，核心类型 FontTableBoundsGuard 负责校验表目录的边界与重叠、按声明长度占用解压预算并按实际输出核销，以及限制复合字形的引用与深度。

公开接口：NewFontTableBoundsGuard(cfg FontGuardConfig) *FontTableBoundsGuard；Config() FontGuardConfig；ParseDirectory(fileSize int, tables []TableRecord) (TableDirectory, error)；PlanDecompress(table TableRecord) (DecompressBudget, error)；ConsumeDecompress(budget DecompressBudget, outLen int) (DecompressBudget, error)；ParseGlyph(glyph GlyphOutline) (GlyphOutline, error)；Load(dir TableDirectory, outputs map[string]int, glyphs []GlyphOutline) (LoadResult, error)；Table(tag string) (TableView, bool)；Stats() FontStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 文件大小必须为正，表数量必须为正且不超过 MaxTables；表名必须是四个可打印字符，重复表名返回 ErrDuplicateTable，非法表名返回 ErrInvalidTag。
2. 每张表的偏移与长度都不为负，偏移加长度不得超过文件大小；越界返回 ErrTableBounds，整份目录被拒绝。
3. 表区间两两不得重叠，部分重叠或包含都返回 ErrTableOverlap；零长度表不占用字节，与相邻区间不构成重叠。
4. 目录校验成功后返回规范化目录，目录计数加一；校验失败不得改变任何计数，也不得发布表索引；目录、表与字形计数都是累计接受数。
5. 压缩表必须先按声明的解压后长度申请预算：声明长度为零返回 ErrInvalidRequest，声明输出相对存储长度的比例超过 MaxDecompressRatio 返回 ErrDecompressRatio。
6. 未压缩表按存储长度占用预算，比例记为 100；压缩表的比例是声明输出相对存储长度的百分比；加载结果里 Tables 是已校验的表视图，Glyphs 是字形数，Budget 是各表实际占用之和。
7. 实际输出按表逐次核销：累计输出超过声明长度返回 ErrDecompressOverrun，整表输出结束后累计值不等于声明长度返回 ErrDecompressUnderrun。
8. 字形点数超过 MaxGlyphVertices 返回 ErrGlyphVertices，声明深度超过 MaxGlyphDepth 返回 ErrGlyphDepth，点数为负返回 ErrInvalidRequest。
9. 复合字形只能引用已接受的字形标识，引用未知标识返回 ErrGlyphReference；同一标识重复接受返回 ErrDuplicateGlyph。
10. 整份加载要么全部成功要么完全不动：目录、预算核销或任一字形失败时，上一次成功的表索引与字形集合保持原样，失败计数加一。
11. 快照保存已校验的表索引、已接受字形、配置与计数；恢复后 Table 查询与统计一致；空载荷或无法识别的载荷返回 ErrBadSnapshot 且状态不变。

另外三处边界需要自行判断：零长度表正好落在相邻表边界时的重叠结论；声明长度大于实际输出时核销差额如何处理；复合字形引用形成环时深度如何计数。

硬约束：表区间登记与重叠判定在同一步完成；解压预算在解压前占用、按实际输出核销，不得先解压再补预算；表数量、解压比、轮廓深度与点数全部封顶；加载成功与索引发布必须原子提交。

请交回两张表部分重叠时的错误与整个字体的可用性、实际输出超过声明长度后的解析停止点，以及加载成功与失败后表索引查询结果的差异。

## 运行方式

```bash
go test ./...
```
