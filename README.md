# batch63-go-game-render-03

模块路径：`gsb/batch63-go-game-render-03`
包名：`task`
实现文件：`camera_pose_blender.go`
用例目录：`tests/`

## 题面

镜头从过肩位切到俯视位时画面先向反方向甩一下再回正；切换途中玩家再次触发镜头，视角会跳过一段目标进度直接落到更远的位置；近距离模型在过渡中穿帮，裁剪面在中间帧倒挂。范围是 gsb/batch63-go-game-render-03 的 camera_pose_blender.go，核心类型 CameraPoseBlender，负责当前位姿登记、目标切换、逐帧位姿混合与结束帧提交。

公开接口：NewCameraPoseBlender(cfg TransitionConfig) *CameraPoseBlender；Config() TransitionConfig；SetFallbackAxis(axis Vec3) error；SetCurrent(pose CameraPose) error；Current() CameraPose；RequestTransition(target CameraPose, frames int) (TransitionReport, error)；Advance() (CameraPose, AdvanceReport, error)；State() BlendState；Progress() (elapsed int, total int)；Stats() BlendStats；Snapshot() ([]byte, error)；Restore(data []byte) error；Reset()；以及包级函数 QuatFromAxisAngle(axis Vec3, radians float64) (Quat, error) 与 QuatAngleBetween(a, b Quat) float64。

需要落地的行为：
1. 初始位姿必须一次登记：位置与四元数分量有限、四元数长度不为零、视场角在零到一百八十度之间、近裁剪面大于零且小于远裁剪面，否则 ErrInvalidPose。
2. 未登记初始位姿就请求切换返回 ErrNoPose；目标位姿按同一条规则校验，校验失败返回 ErrInvalidPose 且不改动当前过渡，也不消耗过渡名额。
3. 过渡帧数必须为正，否则 ErrInvalidTransition；超过 MaxTransitionFrames 时按上限收敛并在报告中标记，上限非正时按一帧处理。
4. 位置沿起止连线的固定缓动曲线插值，曲线在起点与终点斜率为零、中段单调，起止帧分别精确等于起止位置；同一帧号的结果不随调用次数改变。
5. 朝向按四元数最短弧插值，旋转方向由起止四元数点积的符号决定，避免绕远路；任意中间帧都保持单位长度，视场角与近远裁剪面同步线性插值。
6. 结束帧一次性提交目标位姿，提交前对外只暴露插值位姿，渲染侧不会读到一半旧一半新的位姿；提交后状态回到空闲，进度清零。
7. 过渡途中再次请求切换时，从当前插值位姿起算新的过渡，不把旧目标的剩余帧数带入新过渡。
8. 起止朝向恰好相差一百八十度时，按 SetFallbackAxis 登记的备用轴确定最短弧方向；备用轴必须非零。
9. 近远裁剪面插值后若出现近不小于远，按远等于近加 MinClipGap 钳制。
10. Advance 在空闲状态返回 ErrNoTransition，空闲时连续调用不会改变当前位姿；过渡中每调用一次前进一帧，报告给出帧号、总帧数、剩余帧数与是否已提交。
11. Snapshot 包含过渡起点、当前位姿、目标位姿、总帧数、已过帧数与状态；Restore 后继续推进的位姿与未中断时逐位相同。
12. Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot；Reset 清空过渡并回到空闲。

硬约束：同一起止位姿、同一过渡帧数与同一帧号必须产生逐位相同的位姿，所有角度与位姿计算只落在本地内存状态里，不读取外部时钟或随机源（确定性/顺序）；结束帧提交前对外只暴露插值位姿，不出现半提交的目标位姿（并发/原子）；过渡帧数受上限约束，近远裁剪面在插值后仍须满足最小间距（上限/预算）。

请交回一百七十度切换的中间朝向与两端的夹角、过渡帧数收敛后的总帧数，以及快照恢复后剩余帧对应的位姿。

## 运行方式

```bash
go test ./...
```
