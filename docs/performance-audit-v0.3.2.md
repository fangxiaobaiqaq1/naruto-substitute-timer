# v0.3.2 性能审计

## 结论与范围

- 基线：tag `v0.3.2`，提交 `fd9e44d`。审计 Windows Go/Fyne 采集、识别、OCR、显示、诊断，以及 Android Kotlin/JNI/C++ 对应链路。
- 只读审计业务代码；不修改用户已有工作区变更。本文件为新增报告。所有测量、故障注入与 Go overlay 均在 `/home/x/.cache/naruto-audit-v032/`。
- 首轮保留 **3 项 P1 条件性可用性问题、13 项 P2 性能/资源问题或有实测支撑的优化机会**；电脑占用专项补审见第 10 节。没有证据支持 P0，也没有同协议旧版本对照，不能把全部问题说成 v0.3.2 新引入。
- **主要 CPU 热点是模板匹配，不是 goroutine 数量。** 优先减少重复扫描、复用灰度存储；不要先重写线程池、换语言或上 GPU。
- 本轮没有 Windows 真机、Android 真机/ARM64、真实录屏与耗电测量。主机数字不能当成 APK 帧率、Windows 全链路延迟或整机占用。
- **电脑占用补审更正：Windows 实际默认对局 16ms、待机 400ms，并非 80ms。** 下方 80ms 数据保留为低频对照；电脑 CPU、内存、GPU、I/O 的专项结论见第 10 节。

证据标记：**实测** = 本轮测量；**复现** = 本轮隔离故障注入/替身后端；**源码确认** = 分支和调用链确定；**推导** = 根据尺寸/频率计算，不是真机数据。

## 1. 本轮测量

### 1.1 方法

- Linux amd64，Intel Xeon E5-2680 v2，SSE2，无 AVX2；共享主机。
- Go 1.26.10，`taskset -c 0-3`、`GOMAXPROCS=4`、`GOGC=50`。
- 现有 `BenchmarkFrames`：21 场景 × 3 轮，每轮 96 帧；四份低位扰动画面避免静帧缓存把结果测成空操作。该基准逻辑时间步长为 16ms。
- 另用只存在于缓存目录的 Go overlay，对四个场景比较 16ms/80ms 时间步长（每组 96 帧 × 3 轮），再测 80ms 步长的 192 帧尾延迟。
- **80ms 是推进分析时间戳的对照间隔，不是基准真的每 80ms 采集一帧，也不是程序默认采样周期。** 测的是引擎计算，不含 Windows 采集、Fyne、OCR、JNI。程序默认对局 16ms、待机 400ms；帧交付超时另为默认 1.2s。此前将 80ms 当作实际默认节奏的表述不正确。

### 1.2 80ms 对照节奏下的引擎结果（非默认运行节奏）

以下均来自同一轮 192 帧、80ms 模拟时间步长：

| 场景 | 平均耗时 | P95 | 最大值 | 分配/帧 |
|---|---:|---:|---:|---:|
| 合成普通 1920×1080 对局 | 6.34ms | 15.60ms | 18.80ms | 538KiB |
| MuMu 1920×1080 慢路径 | 24.28ms | 43.24ms | 52.58ms | 1647KiB |
| 2560×1600 手工校准训练场 | 42.84ms | 64.51ms | 80.45ms | 2899KiB |
| 2388×1668 特殊忍者校准训练场 | 41.70ms | 59.13ms | 70.60ms | 2724KiB |

**解释：**这组数据说明 80ms 低频对照下的单帧代价，不代表默认电脑占用。实际默认 16ms，处理超预算时程序只等待至少 1ms 后再做下一轮，并不会自动退到 80ms。CPU 占用必须结合实际调用频率和 CPU 时间看，详见第 10 节；也不能把超过 80ms 等同于默认 1.2s 的交付超时。

节奏差异已实测：同一普通对局，三轮中位数从 16ms 时间步长下的 **4.545ms**，变为 80ms 步长下的 **6.465ms**，约增加 **42%**；分配从 304.7KiB 增至 539.3KiB。周期性扫描导致不同采样节奏的每帧摊销不同，但更高的每帧成本不意味着更高的每秒 CPU 占用。`BenchmarkFrames` 的 16ms 与程序默认一致；反而 `timer-lab bench` 的 `max(80, cfg.UI.PollIntervalMS)` 偏离生产默认，其“like the app”描述过时。此前将 16ms 基准说成低估默认负载的结论撤回。

### 1.3 CPU 与分配剖析

对 MuMu 慢路径和 2560×1600 校准场景合并采样：

- `match.nccSpansSSE2`：**80.95% flat CPU**。
- `match.NCC.Match`：**83.90% cumulative CPU**。
- `scene.Catalog.matchIn`：43.02%；`ninja.avatarJobScore`：39.27%；`StartFight → ScoreAll`：29.70%。这些累计调用栈可能重叠，不能相加。
- `image.NewGray` 占累计分配约 70.17%。其中定位到 `scene.go:839` 的场景灰度视图约 **784.8MiB，占整个 profile 累计分配的 61.4%**。
- profile 包含初始化；`image.NewRGBA` 中含基准扰动画面的构造，不可全部归因于线上逐帧分配。

这是合并 profile，不能把某个占比直接换算为单场景耗时，也不能承诺消除该函数就能提速同样百分比。

### 1.4 内存与 OCR

单独进程、引擎 + 双帧缓冲、200 帧后：

| 场景 | 两次 GC 后 HeapInuse | 峰值 RSS |
|---|---:|---:|
| 普通 1080p 对局 | 25.6MiB | 49.6MiB |
| MuMu 1080p 慢路径 | 26.9MiB | 50.9MiB |
| 2560×1600 校准 | 46.7MiB | 82.6MiB |

这不包含实际图形采集缓冲、Fyne、Windows OCR 助手，不能当成完整应用的内存承诺。

Android 原生 OCR 的主机检查：官方 `ocrhost.cpp` 链接本轮编译的静态库，17 张真图各重复四次，68 帧产生 31 个 OCR 任务；**双行并发平均 339.8ms/任务，模型载入 26.4ms，权重 10,761,848 字节**。

- 这证明 OCR 是需要单独管理的较重后台任务，不代表它阻塞每个分析帧。
- 主机工具等待任务完成，且额外持有一个同步模型；其 RSS 不等于线上 Worker 内存，也不代表真机并发争用下的吞吐。
- **上述账号为空不进入 OCR 的条件仅适用于 Android。** Windows 默认战斗 OCR 还会补缺失的忍者名，即使账号列表为空也可能启动助手，不能套用 Android 的触发条件。

## 2. P1：先修条件性可用性问题

### P1-01 Android OCR 压力异常可能使任务永久忙或进程退出

**证据：复现 + 源码确认。**

位置：
- `android/app/src/main/cpp/src/hudtext/engine.cpp:40-47,121-164`
- `android/app/src/main/cpp/src/ocr/recognizer.cpp:252-259,277-294`

`Worker::TrySubmit` 在创建线程前设置 `busy_/started_/task_`，创建失败没有回滚。本轮链接生产对象、注入 `pthread_create=EAGAIN`，结果：

```text
thread_creation_threw=1 idle_after_failure=0 retry_accepted=0
```

即异常发生后，后续 OCR 任务一直被拒绝。复现程序以退出码 3 标记该故障，不是测试通过。

另有两个源码确定的异常出口：行 helper 不捕获 `bad_alloc` 等异常；调用线程抛异常时仍有未 join 的 `std::thread`。前者异常逃出线程、后者 joinable 线程析构，均可触发 `std::terminate`。模型加载也位于任务异常处理之外。本轮没有在手机上注入 OOM，不宣称已复现真机崩溃。

**最小修复：**创建失败回滚或串行回退；RAII 确保所有已启动线程 join；各线程内捕获并传递异常；载入失败转为正常任务错误，恢复 busy。不要只在 JNI 外层加 catch。

### P1-02 混合 auto 采集链共用退避，健康后端被跳过

**证据：复现 + 源码确认。默认 MuMu 单后端配置不触发。**

位置：`internal/frame/source.go:168,213-230,254-261`。

例如合法配置 `auto: [mumu-sdk, leidian-adb]`：第一项打开失败设置共享 5s 退避，同轮 ADB 被跳过；到期后又从失败第一项开始，可持续重复。

本轮仅通过 Go overlay 替换平台后端，生产 scheduler 不变；首后端失败、次后端可返回图片。复现输出：

```text
opened=[mumu-sdk] image_delivered=false
error=leidian-adb 重连等待中：audit: first method unavailable
```

这是共享退避机制的隔离复现，不是 Windows 设备测试。

**最小修复：**按 method 保存 retry/error，记录 client 所属 method；仍保持串行采集，不并行启动全部后端。增加“第一项失败、第二项健康”的断言。

### P1-03 雷电 PNG 回退预算与外层交付预算冲突

**证据：源码确认；实际命令耗时待 Windows 测量。仅雷电路径。**

位置：
- `internal/frame/source.go:287-291,429-446`
- `internal/capture/provider.go:54-59`
- `internal/capture/leidian/client_windows.go:242-270`

外层默认 1.2s；raw 单次预算约 1.1s，失败后 PNG 另有 5s 预算。串行工作预算可达约 6.1s，但外层早已放弃结果。稳定慢于交付预算的 PNG 即便成功，也会持续无法交付；晚到工作不会被逐帧超时取消。

**最小修复：**可取消 ADB 路径贯通逐帧 context，raw/PNG 分享剩余预算；初始化独立预算。确实要支持慢 PNG 时，明确协调交付预算。worker 已有界，不是 goroutine 无限制泄漏，不应靠增加 worker 解决。

## 3. P2：识别 CPU 与内存

### P2-01 Go StartFight 全量判决代价高，同帧失败续接还可能重复

**证据：实测热点 + 源码确认。**

位置：`internal/scene/scene.go:492-520,535-594,854-877`；`internal/engine/gated.go:188-209,255-262,284-288`。

主标志不确定、未进入已确认战斗、双侧 HUD 完整时，`StartFight` 走诊断式 `ScoreAll` 后才判断竞争场景否决。Go 已复用 Decide 的完整扫描，不能说所有模板都重新扫一遍；但六个续接模板没有采用已有峰值提示路径。

1080p 首轮约 6614 个 NCC 位置（未含精扫），四个不同 ROI 合计约 562KB 灰度。此调用链占合并 profile 累计 CPU 29.70%，不代表全部工作可以删除。

竞争布局确认的特定失败分支，还可能对同帧旧布局调用两次 `supportsCurrent`，失败结果未缓存。

**最小修复：**先帧内复用 `supportsCurrent` 布尔结论；再为 StartFight 使用专用判决路径，先处理已有否决证据，续接模板走当前帧 hint-window、失败再全 ROI。保留原阈值、竞争布局否决与两个独立控件要求。

### P2-02 Go auto 已锁定合法布局，仍完整采样备用布局

**证据：源码确认，成本尚未独立拆分。**

位置：`internal/engine/rgb/rgb.go:137-152,463-485`；`internal/engine/rgb/special.go:34-70`。

门控尚未明确 camp/duel，但 RGB 已锁定合法布局时，仍先完成 camp/duel 双侧标题和头像识别，再由 `stickLayout` 返回仍合法的锁定布局。本条件下备用结果不参与当前选择。

**最小修复：**先验证锁定布局，失败才采备用。必须回归切换、遮挡、身份恢复，因为备用 tracker 不再逐帧更新会改变其历史状态；不是无条件提前 return 就能证明等价。

### P2-03 Go 头像节流只限制全扫，逐帧多尺度重检仍重

**证据：实测热点 + 源码确认。**

位置：`internal/ninja/avatar.go:606-612,680-762,902-967`；`internal/match/match.go:173-179`。

500ms 全扫之间仍检查短列表；未确认时最多六候选、每候选十个尺度（超出 ROI 的会跳过，不是固定 60 次 NCC）。已确认身份也有多尺度扫描。`avatarJobScore` 占合并 profile 累计 CPU 39.27%，本轮没有拆分其各模式占比。

memo 只有一个模式槽，full/shortlist 切换时，即使像素相同也可能重新计算。另有小于 48px 模板逐像素搜索的路径，因此降分辨率不保证该部分总是更快。

**最小修复：**相同像素保留 full/shortlist 两份结果，shortlist 以候选 IDs 为键，像素变化同时失效。局部位置/尺度验证属于下一步，需要重验分差及特殊版本的身份安全条件。

### P2-04 Go 场景灰度视图跨帧不断分配

**证据：实测 + 源码确认。**

位置：`internal/scene/scene.go:153-163,828-848`；`internal/match/match.go:188-202`。

帧内共享有效，但 `EndFrame` 丢弃视图，下帧相同几何又通过 `ToGray → image.NewGray` 分配。其累计分配已定位到约 61.4% 的合并 heap profile。这是分配流，不是内存泄漏。

**最小修复：**有界、按当前几何复用灰度存储，增加 `ToGrayInto`，每帧重新填像素；匹配全部完成后才回收。保留原点、stride 和 ROI 语义，不退回全图灰度化。当前 profile 中 GC 不是主要 CPU，不能承诺仅靠池化大幅提速。

### P2-05 Android 缺少 Go 已有的同帧场景工作复用

**证据：源码确认的额外工作。**

位置：
- `android/app/src/main/cpp/src/engine/gated.cpp:120,198-201`
- `android/app/src/main/cpp/src/scene/scene.cpp:423-432,548-552,584-590,736`
- 对照 `internal/engine/gated.go:164-166`、`internal/scene/scene.go:130-175,500-520`

同帧 `DecideAt` 未确认场景，但完整 HUD 触发 `StartFight → ScoreAll` 时，C++ 新建另一 Scorer，重复灰度转换及普通模板完整扫描。Go 有 `BeginFrame/EndFrame` 的帧作用域缓存。不是所有已确认战斗帧都发生双扫。

**最小修复：**移植本帧灰度和完整 ROI 分数复用；不能拿 hint-window 得分或上一帧 cold score 冒充本帧全扫描。用计数测试验证去重，并覆盖竞争场景、主标志遮挡与独立区域条件。

### P2-06 Android OCR 重复内存工作，第三视图构造和取消还不够惰性

**证据：源码确认/形状推导；本轮另测到平均 339.8ms/任务，尚无算子级占比。**

位置：
- `android/app/src/main/cpp/src/ocr/gemm.cpp:79-107`
- `android/app/src/main/cpp/src/ocr/net.cpp:396,414,651,668,1177-1209,1297`
- `android/app/src/main/cpp/src/hudtext/engine.cpp:235,249-263`
- `android/app/src/main/cpp/src/hudtext/images.cpp:85-120`
- `android/app/src/main/cpp/src/ocr/recognizer.cpp:278-284`

固定权重逐行重新 packing；shape-only 操作深拷贝 Tensor；输入和输出复制。宽 560 时，13 个 Reshape/Squeeze 约复制 571,200B/行，arm64 卷积常量 packing 约 6.37MB/行。模型计算本身也很重，不能假设 allocator 是最大热点。

同时，常见只读四行时，六张视图仍先全部构造。以两条 668×57 strip 推导，总行图约 5.48MiB，其中第三视图约 3.16MiB。取消在 RowInput/输入复制之后才检查，失败还会继续预处理其余行。

**最小修复顺序：**取消前置并停止后续行；第三视图按需生成但保持坐标；移动独占输出、避免 shape-only 拷贝；再按 profile 决定常量 packing 缓存和每个并发行独占的有界 workspace。不要共享可写 workspace，也不要改变浮点归约顺序。

## 4. P2：采集、后台功耗和 UI

### P2-07 Android 14+ resize 绕过初始 1280 长边策略

**证据：源码确认 + 字节量推导；历史取舍，不是本版本新增回归。**

位置：`android/app/src/main/java/com/narutotimer/capture/ProjectionCaptureService.kt:121-123,174-191`。

初次使用受限尺寸，resize 回调直接采用系统原生宽高。1280×576 单帧 RGBA 约 2.81MiB，2400×1080 为 9.89MiB，3200×1440 为 17.58MiB，分别约 3.52/6.25 倍。正常 HB 映射路径没有因此增加一次 Kotlin 全帧复制。

**最小建议：**初始和 resize 统一尺寸政策，提供明确的受限长边档位。降分辨率改变识别输入，必须回归小字、头像、宽屏和校准，不属于无条件行为等价优化。

### P2-08 Android 停浮窗后仍保留投屏生产链

**证据：源码确认；保留授权的显式设计，不叫泄漏。**

位置：`android/app/src/main/java/com/narutotimer/service/TimerAccessibilityService.kt:79-92`；`capture/ProjectionCaptureService.kt:219-255`；`capture/FrameLoop.kt:249-257`（后两者同包根目录）。

停止浮窗只停止分析，投屏继续 acquire/offer/close。在持续 60/120Hz 产帧条件下仍有相应频率的回调，尽管分析为零；静止画面可能不持续产帧，实际电量未测。

**最小建议：**提供明确“停止全部”：先停浮窗，再调用现有投屏 stop，避免停投屏后截图兜底被重新启动。若保留“只停浮窗”，清楚说明仍在录屏。

### P2-09 Android 长期未知状态可能保留 16ms 活跃分析节奏

**证据：源码确认 + 调度频率推导。**

位置：`android/app/src/main/java/com/narutotimer/tracker/Session.kt:175-187,240-242,546-590`；`Settings.kt:29-35`（同包根目录）。

已确认对局后，长期 Hold/error/未知画面会保留 fighting，以保护已有时钟；采样节奏也随之保持 16ms，而不是待机 400ms。调度上限相差 25 倍，不等于 CPU 一定相差 25 倍：背压、无新帧和 native 去重仍有效。

**最小建议：**保留对局/时钟语义，同时独立管理采样活跃度。优先明确不可见信号；长期未知降频须有宽限期和立即恢复路径，不能为了省电把未知当结束。

### P2-10 Android seen 磁盘上限未限制 native 运行期存量

**证据：源码确认。仅可选 VS 图片认边/收集路径，默认关闭。**

位置：`android/app/src/main/java/com/narutotimer/AssetLoader.kt:229-249`；`IdentityStore.kt:30,64`；`android/app/src/main/cpp/src/identity/identity.cpp:384-385,408-432`；`src/core/assets.cpp:19-55`（后者同 cpp 根目录）。

磁盘 prune 到 200 张，但新路径持续注册至 native AssetStore，删除的旧 key 未同步移除。以 300×40 不透明灰度 crop 推导，每张约 12KB + 元数据；按 8s 限流理论上界约 450 张/小时、5.15MiB/小时，不是正常对局发生率。完整 reload/进程退出可回收。

**最小修复：**prune 返回删除 key，同步删除 native 资源并失效相关缓存/引用；不要每张图都重载全部资源。

### P2-11 Windows 隐藏迷你窗仍刷新整树

**证据：源码确认，Fyne 实际 CPU 待 Windows 测量。**

位置：`internal/ui/run.go:1343-1345`；`internal/ui/mini.go:454-466`。

正式启动已创建 miniWin，刷新只判断非 nil，不判断可见。单钟约 10Hz 时，隐藏窗口仍至少两次直接 Text.Refresh、一次整树 Refresh 和尺寸计算/次。现有刷新测试没有覆盖 detached mini，计数也遗漏直接 Refresh。

**最小修复：**隐藏时只保存新值/dirty，显示时补刷；可见时只刷新变化字段，尺寸不变不重复布局。

### P2-12 Windows overlay 无 pending 合并，诊断结束后仍可能逐帧投递

**证据：源码确认。**

位置：`internal/ui/run.go:1410,1455-1476`；`internal/ui/diagnostics.go:89,99-104`。

比较结构包含不可见原始状态；状态分数变化仍可投递。停止诊断清空 `diagnostic`，但门控检查保留的 `diagnosticLast`，开过诊断后可长期关闭原本的刷新抑制。revision 在执行时丢弃旧任务，不能阻止它们先进入 UI 队列。

主线程阻塞 T 秒时可累积约 r×T 个任务，r 为实际投递频率；不是固定会产生几百项。

**最小修复：**复用 clock 已有的 latest coalescer；诊断历史对象不作为“诊断运行中”标志；不可见字段不参与普通浮窗刷新判断，诊断标签独立限频。

### P2-13 雷电 raw 路径未使用已有输出缓冲复用能力

**证据：源码确认 + 字节量推导。仅雷电 raw 校准成功后。**

位置：`internal/capture/leidian/client_windows.go:270`；`internal/capture/leidian/adbproto.go:180-182`。

parser 支持复用 dst，但线上固定传 nil。1080p 单帧输出 7.91MiB；若实际能达 20fps，仅此约 158MiB/s 分配流。这不是默认 MuMu 成本，也没有假定 ADB 能跑到该频率。

**最小修复：**复用 MuMu 已验证的双槽所有权约定，几何变化重建、失败不交付。原代码明确要求 owned image，不能直接用一个共享 dst；先核对所有异步消费者是否同步复制。

## 5. 不列入已证实瓶颈的事项

- Android avatar memo 比较 alpha/X，而灰度/NCC 和帧指纹不依赖它。RGB 相同、X 变化且整帧去重未命中时，会产生额外头像重检（`android/app/src/main/cpp/src/ninja/avatar.cpp:838-901`）。但本轮没有设备 X 逐帧变化证据，列为条件风险，不宣称常见。
- Windows OCR helper 在 `SetEnabled(false)` 后仍保活，通常直到 Close；不是泄漏。是否增加闲时释放，要测完整进程树 RSS、线程和重启成本，不能删 DLL 完整性校验。
- Android HB 映射失败后的 Bitmap 兜底仍有全帧回读，direct buffer 已复用。先测兜底命中率，不能归入默认正常路径。
- 无证据支持优先改造 Session 小对象、JNI 字符串或通用线程池。已有 bounded worker、单槽背压、缓存和差异刷新应保留。
- 当前 HEAD 没有 WGC 后端，不把不存在的路径纳入性能结论。更新下载/诊断也不能与默认捕获成本简单相加。

## 6. v0.3.2 本次改动的性能边界

- `assets/templates/manifest.json:53-65` 扩大 `raw-camp-key` 搜索 ROI。按 1080p 现有步长推导，完整扫描位置由 156 增至 600，约 3.85 倍；已命中的小窗口路径基本不变。**不是整体性能下降 3.85 倍**，扩展范围也有修复漏识别的明确功能目的。
- 新增柱间完整标题主要增加冷标题搜索；六槽、纲手行偏移仍是局部豆采样，未发现新加全图遍历。
- 默认 auto 黑边判断是有界网格，不是全图扫描。不能为了省成本直接退回 stretch，破坏本版黑边修复。
- 本版新截图回归没有自动加入 `/ssd/work/perf-corpus/real`，功能截图通过不等于新场景性能已覆盖。

## 7. 验证结果与缺口

### 已执行

1. `go test -tags ci ./...`：19 个有测试包通过，9 个包失败，10 个包无测试。93 项顶层失败中，92 项涉及缺失配置/截图语料（含需要十帧但目录为空的用例），另 1 项是安装目录测试与 Linux 配置路径行为不符。**全套不通过，不能报全绿。**
2. 针对 v0.3.2 黑边、柱间、纲手、帧边界与并发的选定 `-race` 检查，7 个包全部通过；不是所有测试都做了 race。
3. Android native `perf_kernels_test.sh`：**2,606,726 checks passed**，运行 scalar/SSE2；本机无 AVX2，没有执行 AVX2 分支，更不是 ARM64 真机验证。
4. 21 场景三轮 Go 基准、4 场景节奏对照、4 场景尾延迟、CPU/heap profile、3 个独立内存足迹进程。
5. Android 原生 OCR 主机任务计时，以及线程创建失败注入；Windows 混合后端共享退避的 Go overlay 复现。
6. 电脑占用补审：8 个独立进程资源实验，真实等待 16/80/400ms 节奏，涵盖静帧去重、背景变化、全 ROI 变化、持续未知慢路径及 60 秒存量观察；结果与限制见第 10 节。

### 需要补齐

- 将必要配置和脱敏小语料随测试提供，消除依赖私人 inbox 的回归盲区。
- 性能基准同时覆盖 16ms/80ms/400ms 逻辑时间，记录 p50/p95/p99、首次进入、未知画面、切换布局，不只平均 ns/op。
- Android 真机：高刷/旋转/Android 14+ resize、后台停浮窗、长期未知、OOM/线程资源受限；采集 PSS、CPU、掉帧、温度/耗电和阶段耗时。
- Windows 真机：默认 MuMu 与可选雷电分别测采集 p95/超时、Fyne 主线程队列、显示隐藏切换和 OCR 进程树；不得仅用引擎微基准代表端到端。

## 8. 建议实施顺序

1. **可恢复性**：OCR 线程异常收尾、混合后端退避隔离、ADB 预算一致性。先留下失败复现，再修复。
2. **不改识别语义的重复工作**：Android 同帧场景 memo、同帧 supportsCurrent 复用、Go 有界灰度存储、隐藏 mini/overlay coalescing。
3. **高成本但需要更多等价性验证**：StartFight 专用判决、auto 锁定布局先行、头像双模式 memo、OCR 按需视图/常量 packing。
4. **明确产品取舍**：投屏分辨率档位、停止全部、未知状态节能。不能用降分辨率、降采样或放宽阈值来冒充不影响准确性的优化。

## 9. 复现与原始产物

目录：`/home/x/.cache/naruto-audit-v032/`。

- `frames-bench.log`、`cadence-bench.log`、`tail-bench.log`
- `cpu.pprof`、`heap.pprof`、`factory-profile.test`、CPU/分配 top 文本
- `footprint-*.log`
- `go-tests.log`、`focused-race.log`、`native-kernels.log`
- `ocr-host.log`（任务均耗时不含模型加载）、`native/ocrhost`
- `ocr-thread-failure.cpp`、`ocr-thread-failure.log`（退出 3 为故障已复现）
- `fallback-overlay.json`、`fallback_audit_test.go`、`capture_registry_stub.go`、`fallback-audit.log`（预期失败证明备选被跳过）
- `cadence-overlay.json`、`cadence_bench_test.go`（仅测试注入，不修改仓库源码）

主要命令：

```sh
export PATH=/home/x/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.26.10.linux-amd64/bin:$PATH
export GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off GOMAXPROCS=4 GOGC=50
OUT=/home/x/.cache/naruto-audit-v032

taskset -c 0-3 go test ./internal/engine/factory -run '^$' \
  -bench '^BenchmarkFrames$' -benchtime 96x -count 3 -benchmem

taskset -c 0-3 go test -overlay "$OUT/cadence-overlay.json" ./internal/engine/factory \
  -run '^$' -bench '^BenchmarkAuditCadence/.*/80ms$' -benchtime 192x -count 1 -benchmem

go tool pprof -top "$OUT/factory-profile.test" "$OUT/cpu.pprof"
go tool pprof -top -alloc_space "$OUT/factory-profile.test" "$OUT/heap.pprof"

go test -overlay "$OUT/fallback-overlay.json" ./internal/frame \
  -run '^TestAuditMixedFallback$' -count 1 -v

HOSTCHECK_OUT="$OUT/native" EXTRA_CXXFLAGS='' EXTRA_LDFLAGS='' \
  taskset -c 0-3 bash android/app/src/main/cpp/tests/perf_kernels_test.sh
```

## 10. 电脑占用专项补审：CPU / RAM / GPU / 磁盘 / 后台

本节针对“会占电脑多少资源、会不会与游戏争抢资源”，而非仅讨论每帧识别延迟。**结论：存在值得优先处理的 CPU、短命内存分配和后台资源保留开销；但没有 Windows 真机数据，不能宣称已测得完整程序占用或游戏掉帧幅度。**

### 10.1 生产默认、隐藏与未知状态

- 默认对局 **16ms**、确认非对局 **400ms**。处理时间计入周期；超预算时仅等至少 1ms 后继续，不自动降到 80ms。来源：`internal/config/config.go:370`、`internal/ui/run.go:530-551,713-723`。
- `timer-lab bench` 默认仍用 `max(80, cfg.UI.PollIntervalMS)`，其“like the app”描述过时。因此第 1 节 80ms 数据是低频对照，不能推导默认占用。
- **隐藏、迷你模式和最小化不改变捕获频率。** 它们不是暂停键。没有证据说隐藏窗口还在持续 GPU 绘制，但应用层刷新、采集、分析仍可能继续。
- **Windows 也有“长期未知仍保持高速采样”的条件路径**：此前已进入对局，之后持续 Hold/error，`captureOnce` 提前返回而不清 `s.fighting`，因此继续选 16ms。新启动就未知则通常仍是 400ms。来源：`internal/ui/run.go:777-817`。
- 无倒计时时 clock loop 仍每 200ms 唤醒；有时钟则按十分秒边界唤醒。没有发现 Go 层忙等；native SDK 内部是否自旋需真机验证。

### 10.2 实际等待节奏下的 CPU 与内存实验

**方法与限制：**同一 Linux/SSE2 主机，Go 1.26.10，固定四个可运行逻辑 CPU、`GOMAXPROCS=4/GOGC=50`；每个场景独立进程，通常 12 秒，另做 60 秒观察。重用双帧缓冲，直接调用生产 `dedupedAnalysis`；按 `max(interval - work, 1ms)` 真正等待，取进程 user+sys CPU 时间，而不是把 ns/op 当 CPU%。

覆盖的是：模拟画面更新、全帧指纹、去重和 `factory.New` 识别子链。**不含真实 SDK/ADB、Fyne、Windows OCR helper、更新与诊断。** 两帧之外不预存整段视频，避免回放语料本身污染 RAM。

`CPU核等效 = 进程CPU秒 / 实际墙钟秒`。1.0 表示一个逻辑处理器持续繁忙的时间量；不是整台电脑的 1%。按时间口径，1.6 核在八逻辑处理器上相当于约20%总 CPU，但这只是单位换算，**不是对另一台八线程 Windows 电脑的性能预测**。

| 受控场景 | 目标间隔 | 实际处理次数/s | CPU 核等效 | 实验进程 RSS | 分配流量 |
|---|---:|---:|---:|---:|---:|
| 1080p 完全静止，分析去重命中 | 16ms | 60.2（实际分析0次） | **0.13** | 38.3MiB | 0.03MiB/s |
| 合成对局，仅背景变化，HUD 固定 | 16ms | 59.9 | **0.41** | 49.2MiB | 14.14MiB/s |
| 合成对局，每帧各 ROI 都有低位变化 | 16ms | 59.2 | **1.08** | 50.2MiB | 17.63MiB/s |
| MuMu 1080p 持续未知慢路径，保持对局频率 | 16ms | 40.0 | **1.63** | 52.4MiB | 63.10MiB/s |
| 2560×1600 校准未知慢路径，保持对局频率 | 16ms | 22.3 | **1.51** | 82.8MiB | 61.99MiB/s |
| 同一高分辨率慢路径，低频对照 | 80ms | 11.5 | **1.09** | 82.9MiB | 32.63MiB/s |
| 无 HUD 的变化画面，按非对局频率 | 400ms | 2.5 | **0.17** | 49.9MiB | 2.98MiB/s |

重要解释：

1. “处理次数/s”是实验调用率，**不是游戏 FPS**。每帧 ROI 扰动是缓存压力负载，不是普通游戏画面的平均统计。
2. MuMu/校准慢样本本次均返回 Hold，故 16ms 行对应“此前对局状态尚未退出”的条件压力路径；不能说所有正常 MuMu/平板对局必然占这些 CPU。新启动未知应另看低频状态。
3. 静帧去重有效，但不是免费：仍要检查整帧指纹。实际 MuMu 还需完成本次截图与后处理，静帧去重并不会省掉此前的采集工作。
4. 全应用的采集成本会影响处理频率，其他组件又增加 CPU；不能把这里的 CPU 数字简单当下限再逐项相加。
5. 16→80ms 不保证省80% CPU。本例慢路径实际调用率本来就低于62.5/s，降低目标频率还改变周期扫描的摊销，本轮仅由约1.51降至1.09核。降频影响观测密度，只能作为显式节能档并回归准确率。

**内存是否泄漏：**同一高分辨率慢路径持续60秒，CPU约 **1.54核**、分配 **60.49MiB/s**，发生 **174次GC**，GC stop-the-world 暂停合计约 **26.2ms**。RSS在10/20/30/40/50/60秒分别约81.97/82.70/82.85/82.91/82.96/83.19MiB；末尾两次GC后 HeapInuse为46.82MiB。

这是“大量短命分配、有限存量”的证据，不是每秒永久增加60MiB。60秒内未见线性失控增长，**不等于排除了数小时、OCR、诊断或反复切换路径的泄漏**。STW本轮也不是主要时间消耗，不能把所有CPU或卡顿风险都归罪于GC。

### 10.3 整个电脑端的内存账本

**默认 MuMu 双槽**：两张 RGBA 合计 `8×宽×高` 字节，另有一行翻转缓冲和行哈希。`internal/capture/mumu/frames.go:15-65`、`mumu_windows.go:167-197`。

| 采集分辨率 | 两槽纯像素容量 |
|---|---:|
| 1920×1080 | 15.82MiB |
| 2560×1600 | 31.25MiB |
| 2880×1800 | 39.55MiB |
| 3840×2160 | 63.28MiB |

这不包含引擎模板/缓存、Go 堆余量、SDK、UI、GPU资源与OCR助手；也不是每帧重新分配。尺寸变化期间旧缓冲等待GC，峰值可能更高。按1080p和目标62.5次/s推导，每秒经过的原始像素载荷约494MiB；这是载荷流量，**不是494MiB/s的分配量，也不是整个内存总线带宽**。

- PrintWindow 显式启用时，还有两槽客户区 RGBA 和整窗 DIB；DIB 属于原生内存，不在 Go Heap 中。切回 MuMu 后部分缓存没有立即清空，不应把各 backend 一概相加成默认内存，也不应认为切换即全部释放。
- Fyne 对象、字体和已经显示过的窗口 GL context 可继续驻留。默认首次只创建必要原生窗口，不能把隐藏 mini 对象直接算成第二个已分配 GL context。
- **OCR helper 是另一进程**，模型/ORT原生内存不在主进程 Go Heap 中。应看主进程和助手的 Private Bytes/Working Set，而不是只看主 EXE。
- 主入口默认 `GOGC=50`，但助手在包 init 中执行并退出；没有显式环境 GOGC 时，它不经过 main 的设置，且 ORT 原生内存不受 Go GC 控制。继续调低主进程 GOGC 不是释放助手内存的办法。
- 可选雷电 raw 仍逐帧新建 RGBA；1080p每帧7.91MiB，若实际20fps，仅输出即约158MiB/s分配。这个成本不能归到默认 MuMu。

### 10.4 OCR、GPU和后台驻留

**Windows OCR 默认允许工作，不要求先填写账号。** `needs` 包含任一侧忍者名缺失；在文字像素满足条件时也会提交任务。首次请求才启动 helper，不是打开程序立即运行模型。来源：`internal/engine/factory/factory.go:109-114`、`internal/hudtext/engine.go:458-492`。

- 缺失信息时至少间隔400ms提交；任务更慢时可能连续串行工作。已由OCR补齐通常2秒复查；模板已满足且无其他需要时不提交。
- 关闭战斗OCR/离开对局没有释放助手的策略。session、线程池和模型可能继续驻留，等待下一条stdin；这是保活取舍，不是已证明的泄漏。两种OCR均关闭或长时间无需求时，可考虑异步释放、下次重建。
- 默认本地 reader 选择彩色 sheet，但 `buildSheet` 仍构造完整灰度 sheet及灰度中间图，造成可避免的CPU/分配。位置：`internal/hudtext/images.go:42-43,165-202`。先按reader能力避免无用表示，无须改变识别视图或阈值。
- **“OCR GPU加速”不是整个程序的GPU开关。** 默认 false 只表示不尝试OCR DirectML，Fyne仍使用GLFW/OpenGL。通常界面绘制文字/矩形，不是把每帧全屏游戏图上传为UI纹理；校准预览另计。
- 内置 runtime 来源明确为 **ONNX Runtime CPU DLL**；DirectML调用失败会被忽略并回退。勾选不能作为GPU执行成功的证据，应显示实际执行后端/回退原因，不应宣称该选项已经减轻CPU。来源：`internal/ocr/local_windows.go:84-96`、`internal/ocr/neuraldata/provenance.json:29-46`。
- Fyne有60Hz事件ticker，但只有可见且dirty的窗口才绘制；不能说待机固定60fps渲染。Hide与最小化也不是同一回事，实际GPU提交与显存需Windows测量。

**后台CPU重点：**隐藏 mini 仍做控件刷新与布局、停止诊断后仍可能逐帧投递，这些都是明确的应用层无效工作。先修它们，比删除全部缓存或重写GUI更稳妥。保持后台计时是功能需求，应提供明确暂停/节能状态，而非擅自把最小化等同于退出。

### 10.5 磁盘 I/O、诊断、更新与日志

| 功能 | 默认是否发生 | CPU/RAM/I/O边界 |
|---|---|---|
| 原帧PNG/HUD诊断 | 默认关闭；需用户开启 | 原帧无独立时间节流，可信对局帧均可申请；HUD最多500ms一次。共用一个PNG worker和64MiB逻辑像素预算，**不是总RSS上限** |
| JPEG回放 | 默认关闭；独立选择 | 最多1Hz，宽最多720px、质量75，队列4项＋在处理项；边缩放边复制。保留最后180秒图像、64MiB图像预算 |
| 元数据诊断 | 默认关闭；显式debug开启则自动开启此项 | 一个JSONL worker，队列4096项；两份JSONL共享64MiB额度，不是每份各64MiB |
| 后台更新检查 | 正式版默认开启，Gitee源 | 启动10秒后检查，此后每次检查结束再等6小时；失败也不紧密重试。默认不下载EXE |
| 下载/安装更新 | 用户触发 | 单EXE≤256MiB，128KiB缓冲流式写盘/哈希；安装另有校验、helper、暂存与备份 |
| crash日志 | 默认开启 | 正常不逐帧写；恢复性panic堆栈最多每分钟一条。1MiB是启动轮换阈值，不是运行期硬帽 |
| 对手身份裁图 | 默认不保存 | 需可选VS认边及相关身份条件；成功保存最多8秒一次，保留最新100张程序裁图 |

关键源码：`internal/diagnostics/recorder.go:299-318,385-478,579-655`、`hud.go:14-31,59-99`、`replay.go:227-345,549-622`（后两者同 diagnostics 目录）；`internal/updates/monitor.go:8-10,47-66`；`internal/updates/cache.go:13-58`；`internal/identity/identity.go:529-621`。

**本轮确认的I/O/存量问题：**

1. **诊断是单会话限额，没有全局保留政策。** PNG/HUD正式组合的图像额度合计1GiB，另有64MiB JSONL和64MiB回放图像；合计分项可达1152MiB，另加manifest/report/ZIP。多次会话与导出继续累加，`RetentionFiles=100`不清理这些目录。应提供按总空间/年龄的会话清理或清晰的清理入口。
2. **停止录制不等于资源立即归零。** 要排空已接受任务，回放还会读JPEG、解码、加标注、重新编码。最后Recorder保留统计，原帧buffer归还sync.Pool；这会产生可解释的停止后短时CPU与写盘活动。重复启动可与旧writer排空短暂重叠，容量帽是每个Recorder而非全进程硬帽。
3. **180秒回放不是全部元数据的180秒环。** 历史 `q.frames` 仍追加，prune扫描历史，manifest也含历史；受上层100,000次观测边界约束，不能称无限泄漏，但长会话RAM/扫描工作会增加。
4. 支持ZIP默认不含图像，但脱敏文本会整文件读入并构造输出；大日志导出可产生RAM峰值。独立Replay ZIP对已经压缩的JPEG仍做Deflate，增加可选导出的CPU工作。相关位置：`internal/support/bundle.go:129-192`、`privacy.go:251-274`、`internal/diagnostics/replay.go:741-763`。
5. 更新缓存清理只在正常启动异步运行一次，只清已知、目录和文件均超过24小时的条目；没有持续清理或总版本数硬帽。默认六小时检查覆盖固定feed，不会按检查次数不断下载大EXE。

**排除误报：**`SaveOnLowConfidence=true/MinimumIntervalMS=5000` 是无消费者的兼容字段，不存在据此“默认每5秒保存一张截图”的执行路径（`internal/config/config.go:216-220`）。不要把可选诊断的SSD、编码CPU开销算进正常运行。

### 10.6 针对电脑占用的修复顺序

1. **先省无效工作：**隐藏mini只存状态、overlay pending合并、结束诊断恢复刷新门控、默认彩色OCR不再生成无用灰度图。
2. **降低持续CPU和内存带宽：**同帧重复识别复用、有界灰度缓冲、头像memo；用16ms实际节奏的 CPU秒/秒、MiB/s、私有内存重新验收，不只看ns/op。
3. **管理后台资源：**明确暂停/节能档；长期未知的采样活跃度与“保留倒计时”解耦；OCR无需求时按策略释放助手。不能为了省资源删除未知保护或偷偷降低采样准确率。
4. **管理可选功能存量：**诊断会话/导出总空间政策、长回放历史精简、日志运行期轮换。无需为了省默认CPU优先关闭每六小时一次的更新检查。
5. **GPU如实反馈：**报告实际OCR执行后端；先确认当前包支持再声称GPU卸载，且不要把OCR开关当成Fyne/SDK的总GPU开关。

### 10.7 尚未完成的Windows实测与复现产物

尚缺：真实主进程＋OCR/ADB相关进程的CPU与Private Bytes/Working Set、原生DIB/SDK占用、GPU引擎与Dedicated/Shared Memory，以及同场景开/关计时器的游戏帧时间对照。**因此不能宣称“完整程序只占50～83MiB”，也不能宣称已证明不影响游戏或会掉多少帧。**

真机应分别测：确认非对局、正常对局、持续未知、隐藏/最小化、OCR首次启动/关掉后、诊断开/停后、切换backend；固定模拟器分辨率和FPS，用同一回放做开/关计时器A/B。主进程与助手共享映射页可能被工作集合计重复统计，需同时看私有内存，而不是只把RSS机械相加。

缓存目录内新增：`pc-*.log`、`pc-resource-exits.json`、`pc-resource.test`、`resource-overlay.json`、`resource_frame_bridge.go`、`pc_resource_test.go`、`run-pc-resource.py`。资源测试有断言：全ROI变化必须每帧分析、静帧预热后必须命中去重；8个进程均通过。桥接只在overlay中暴露生产去重入口，**未复制或改写生产去重算法，未改业务源码**。

```sh
# 8个独立进程，约2.5分钟；CPU亲和性按本机可用CPU调整。
python3 /home/x/.cache/naruto-audit-v032/run-pc-resource.py
```
