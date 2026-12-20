# 火影忍者手游替身计时器 | Naruto Mobile Substitution Timer

[![License: MITNC-1.0](https://img.shields.io/badge/License-MITNC--1.0-red.svg)](LICENSE)

**免费开源、自带端侧开源 AI 模型的《火影忍者》手游替身 CD 计时工具**：本地端侧 AI（`M0` 场景门控 + `M1` 替身豆与特殊能量条 + `M3` 242 忍者头像）与传统规则视觉双引擎驱动，搭配本地 OCR 自动认边，在悬浮窗实时显示对方或双边替身冷却倒计时，支持决斗场与训练场。提供开箱即用的 **Windows 单文件 EXE / Android APK**，以及完整应用源码与 **开源 AI 模型权重**，不只是算法演示。

**Windows 10/11 x64（MuMu / 雷电 LDPlayer · DirectML GPU / 混合 / CPU）· Android 12+（手机 / 模拟器 · 零依赖原生 C++ NEON AI 引擎）· Go/Fyne + Kotlin/C++17 · 原创代码与自研模型 MITNC-1.0（MIT + NO CLAUDE）**

An open-source substitution cooldown timer for **Tencent Naruto Mobile**, powered by **open-source on-device HUD AI models** (`M0` scene/modal gate, `M1` 192×64 bead & special-energy-bar detector, `M3` 242-ninja 128-D avatar embedding) plus local OCR on Windows (MuMu / LDPlayer with DirectML Hybrid / GPU / CPU inference) and Android 12+ (zero-dependency native C++17 ARM64 NEON / x86_64 AVX engine). Ships ready-to-run EXE/APK binaries, full Go/Fyne + Kotlin/C++ source code, and source-available ONNX / NTM1 model weights under **MITNC-1.0 (`LicenseRef-MITNC-1.0`, MIT + NO CLAUDE — excluding Anthropic / Claude)**; third-party assets retain their own notices.

[下载最新版 (`v0.4.2`)](https://github.com/fangxiaobaiqaq1/naruto-substitute-timer/releases/latest) · [官网与教程](https://hy.312166.xyz) · [Gitee 国内镜像](https://gitee.com/xiaobaiqaq/naruto-substitute-timer/releases) · **[开源 AI 模型 (`models/`)](models/README.md)** · [使用说明](docs/使用说明.md) · **[详细项目索引](docs/INDEX.md)** · [复用与二次开发](#复用与二次开发)

**索引直达：** [搜索词与功能](docs/INDEX.md#按搜索词找功能) · [开源 AI 模型规范](models/README.md) · [Windows 源码](docs/INDEX.md#windows-源码索引) · [Android 源码](docs/INDEX.md#android-源码索引) · [开发测试与发布](docs/INDEX.md#开发测试与发布) · [平台与复用边界](docs/INDEX.md#平台支持与复用边界)

> **本软件永久免费开源**，请仅从本 GitHub 仓库、[Gitee 官方镜像](https://gitee.com/xiaobaiqaq/naruto-substitute-timer/releases) 或 [官网](https://hy.312166.xyz) 免费下载。
> **BUG 反馈 QQ 二群：`1139879235`**（一群 `1109044204` 已满）。反馈识别、MuMu SDK、截图或多开问题时，可在设置页直接导出「即时回放 ZIP」或「支持诊断包 ZIP」。

---

## v0.4.2 / v0.4.1 重大更新亮点

- **独立副计时窗口（Windows & Android 双端同步）**：单独悬浮显示对面 **一技能 / 二技能 / 54 种满级秘卷 / 固定 20s 通灵** 倒计时（`v0.4.2` 热修已将通灵默认冷却修正为官方固定 20 秒并自动迁移旧配置），自动联动主引擎识别到的对面忍者切换默认冷却，支持自定义任意冷却/技能简称、提前冷却 X 秒补偿与 Windows 全局热键（`F1–F6`）。
- **多层离线语音识别 + GTCRN 神经降噪 + 个人词声纹**：内置 **Zipformer 流式中文 ASR + Silero VAD + 0.51 MB GTCRN 神经降噪**，支持一键下载 **SenseVoiceSmall INT8** 方言高精度包，以及分组式个人词声纹校准（基础槽位 / 秘卷组 / 通灵组 + 自定义通灵 + `★` 星标置顶 + 原始音频母带免重录迁移）。
- **可选国内大厂云端语音扩展（BYOK）与麦克风试听增益**：本地离线仍为默认，支持自填 URL & API Key 接入硅基流动 / 阿里云百炼 / 智谱 / 阶跃 / Groq 等同传语音接口（本地声纹 `< 5 ms` 优先触发、异常自动回落离线）；新增 **0.5×–6.0× 软限幅麦增益** 与 **3 秒录音试听/重放诊断**。
- **声纹灾备、跨端备份、自动清缓存与内置教程**：原子保存 + `.bak` 滚动恢复 + Windows 便携版 `%APPDATA%` 镜像备份 + Windows ↔ Android `.ntbackup.json` 一键导入导出 + 启动自动清理旧版哈希运行库缓存；主设置与副计时设置均新增 **使用教程** 专区。

## v0.4.0 端侧 AI 引擎核心亮点

- **全平台端侧开源 AI 智能识别引擎（默认开启，可随时秒切纯代码）**：
  - 自研并完整开源 `M0 + M1 + M3 + 242 忍者图库`，全部在本地离线运行、不上传任何画面；可在设置页或安卓局内悬浮窗随时一键关闭并立即释放模型内存、切回纯代码规则引擎（无需重启）。
  - 全面攻克 **血条下方带特殊能量条的忍者**（侠隐佐助、九喇嘛水门、百战鼬、纲手、扉间等）、**红/紫特殊色豆**（暴怒六尾鸣人、十尾带土等）、**6 豆角色**（柱间等）以及 **暂停/换人/结算弹窗误触**，并具备 **AI 对局延续救援** 消除特殊色豆偶发掉线「待识别」。
- **Windows 桌面端：DirectML 混合 / 纯独显 / 纯 CPU 推理与 7 倍延迟优化**：
  - 支持在「设置 → 常规 → AI 智能识别」自由切换 **混合（CPU+GPU，推荐）**、**纯独显（DirectML）** 或 **纯 CPU**，把 CPU 算力让给模拟器；单文件便携版 `timer-app.exe` 已内置全部 AI 模型与 DirectML 运行库，在线更新开箱即用。
  - 零分配单趟定点双线性裁切 + 左右双侧 `Batch=2` 单次 DirectML 提交 + AI 生效时跳过旧版 242 头像全图 NCC 扫描，1080p 对局「引擎分析」P50 延迟降低 **7.4×**（`36.13 ms → 4.88 ms`）。
  - 新增 **设置页直出「即时回放」开关与一键导出**、**倒计时结束前语音/音效提醒**、**实时性能监控面板**、**可调对局截图间隔**，并修复设置页鼠标滚轮与右侧滚动条无法拖动的问题。
- **Android 手机端：零依赖原生 C++17 NEON AI 引擎（仅 7 MB 资产）**：
  - 整套 `M0 + M1 + M3 + 242 忍者 FP16 图库` 静态折叠为 **6.98 MiB** 未压缩零拷贝 `NTM1` 资产（APK 约 26 MB），由自研纯 C++ ARM64 NEON `8×12` FMLA / x86_64 AVX `6×16` 预打包内核执行，与 FP32 ONNX Runtime 在 1,000 组真实对局向量上 **100.00% 一致**。
  - 默认双边计时装好即用，适配 Android 14+ 录屏尺寸变化、挖孔屏/宽屏 HUD 与开局/换人自动认边，主界面与局内悬浮窗均支持随时开关 AI 引擎并实时查看耗时。

---

## 开源端侧 AI 模型与独立热更新（`models/`）

项目自研的 3 个轻量 HUD 视觉模型与 242 忍者特征图库**全部随仓库开源**，并独立托管在专用模型仓库 **[GitHub (`naruto-substitute-models`)](https://github.com/fangxiaobaiqaq1/naruto-substitute-models/releases)** 与 **[Gitee 国内镜像](https://gitee.com/xiaobaiqaq/naruto-substitute-models/releases)**：

- **模型独立更新，无需重装软件**：模型按日期编号（如 `m2026.12.18`）独立发布，Windows 与 Android 客户端均支持从 Gitee / GitHub 拉取最新或历史模型包，经 SHA-256 与兼容性校验后**免重启热更新生效**。
- **永久保留全部历史模型版本**：GitHub 与 Gitee 独立模型仓库完整归档所有历史模型版本，客户端本地同样保留已下载的历史版本及内置基线模型，随时可一键回滚或切换。

详细张量规范、ROI 几何、安全门闩阈值与 Python/Go/C++ 接入示例见 **[`models/README.md`](models/README.md)**。

| 模型 | 架构与职责 | 输入 → 输出 | 桌面端（ONNX） | 移动端（NTM1） |
| --- | --- | --- | --- | --- |
| **`M0` SceneNetTiny** | ~47K 参数深度可分离 CNN；8 类 HUD 场景与暂停/换人/结算弹窗门控 | `[B, 3, 96, 160]` → `[B, 8]` | INT8 `88.5 KiB`<br>FP32 `195.5 KiB` | `96.8 KiB` |
| **`M1` BeadNetV3** | Inverted-Residual + 纵向行注意力；6 槽位替身豆状态 + `0/9/13px` 能量条偏移（支持 `Batch=2`） | `[B, 3, 64, 192]` → `[B, 6, 4]` + `[B, 3]` | INT8 `1.00 MiB`<br>FP32 `3.44 MiB` | `1.73 MiB` |
| **`M3` AvatarEmbedNet** | `MobileNetV4-Conv-Small` + 128D L2 嵌入（ArcFace + DINOv2 蒸馏）；242 忍者开集匹配、支持免重训增量扩展 | `[B, 3, 64, 64]` → `[B, 128]` | INT8 `2.82 MiB`<br>图库 `121 KiB` | `5.07 MiB`<br>FP16 图库 `60.5 KiB` |

---

## 已实现的功能

- **AI + 规则双模替身识别与自动计时**：默认启用端侧 AI 引擎，也可随时秒切纯代码规则引擎；精准识别普通豆、特殊能量条、特殊色豆与 6 豆角色变化，显示对方或两边替身 CD（照美冥/半藏双候选 15s/10s）。严格坚持「宁可未知，绝不误扣」，遮挡或置信度不足时不凭旧画面猜替身。
- **倒计时提醒与悬浮窗**：支持剩余 N 秒提示音/自定义 WAV 提醒；完整 / 迷你计时浮窗（`Ctrl+M` 切换），可自由调整位置、大小、字号与透明度。
- **本地 OCR 自动认边与开局/换人认边**：识别游戏账号名自动判定我方左右，支持对面反推与 VS/换人画面提前认边，也支持手动换边；Android 版默认双边计时无需填名。
- **多分辨率与特殊屏幕适配**：覆盖 16:9、宽屏、带鱼屏、平板与挖孔屏，支持豆与头像区域校准，校准方案可在电脑与手机之间导入导出。
- **本地运行与隐私边界**：全部 AI 模型、忍者资料、场景模板、OCR 与 DirectML 运行依赖均已内置；不上传截图，不读取游戏内存，不注入或修改游戏；Android 无需 Root。

---

## 下载与使用

到 [GitHub 最新发布页](https://github.com/fangxiaobaiqaq1/naruto-substitute-timer/releases/latest) 或 [Gitee 国内镜像](https://gitee.com/xiaobaiqaq/naruto-substitute-timer/releases) 选择：

- **`timer-app.exe`**：Windows 10/11 x64 单文件便携版，**已内置全部 HUD AI 模型、OCR、DirectML 运行库与离线语音引擎**，放在可写目录双击即用。
- **`naruto-timer-universal.apk`**：Android 12+ 通用正式签名版（`arm64-v8a` / `x86_64`，含 7 MB 原生 NEON HUD AI 模型与内置离线语音引擎）。
- **`naruto-timer-v0.4.2-windows-x64.zip`**（GitHub）：附带 `timer-lab.exe` 等诊断 CLI、外部 `models/` 目录与第三方许可文件。

**Android：** 安装 APK 后，按 App 指引开启无障碍服务 → 启动悬浮计时 → 授权录屏识别（推荐）；默认双边计时且已启用原生 NEON AI 引擎，详见 [手机版使用说明](docs/使用说明.md#手机版android)。

**Windows：** 启动 MuMu 或雷电与火影忍者，然后打开 `timer-app.exe`：

1. 在「设置 → 常规」选择我方左/右或填写账号名自动认边；在「AI 智能识别」区按硬件情况选择 **混合（推荐）/ 纯独显 / 纯 CPU** 或关闭切回纯代码模式。
2. 默认自动检测运行游戏的模拟器实例（MuMu 使用原生 SDK；雷电使用本机 `ldconsole.exe` + `adb.exe` 及可选窗口截图回退）。多开时可在「设置 → 模拟器」指定对应实例。
3. 进入决斗场或训练场自动识别豆数并计时；可在「设置 → 常规」按需调节对局截图间隔、倒计时提示音、即时回放录制与实时性能监控。

无需安装 Go、Python、CUDA 或额外 OCR/VC 运行库。程序未购买商业代码签名，Windows SmartScreen 提示时点击「更多信息 → 仍要运行」即可。

---

## 更新与版本

悬浮窗标题与「关于与更新」显示当前版本。正式版默认在启动约 10 秒后检查更新（默认国内 Gitee 源，可在页面切换 GitHub 源），之后最多每 6 小时检查一次；自动检查**只提醒、绝不静默下载或重启**，可在设置中关闭。

在线更新流程：下载 `timer-app.exe` / APK → 校验官方 SHA-256、文件大小与版本号 → 用户手动点击「重启并更新 / 安装」。升级保留原有配置与校准方案，Windows 版保留 `.previous` 备份。

---

## 设置、数据与诊断

- **配置与缓存目录**：安装版配置位于 `%APPDATA%\NarutoTimer`，便携版位于程序目录 `config.json` 与 `debug/`；嵌入式 AI 模型、DirectML、OCR 与更新缓存位于 `%LOCALAPPDATA%\naruto-timer`。
- **外观与迷你浮窗**：支持调整计时浮窗不透明度（40%–100%）与字号（25%–300%），`Ctrl+M` 切换无标题栏迷你浮窗并可拖拽缩放。
- **即时回放与性能监控**：在「设置 → 常规 → 即时回放与诊断」可直接开关 1fps 轻量停止前 3 分钟回放并一键导出回放 ZIP（含同帧原图、AI/经典识别标注与时间线）；「设置 → 性能」与「诊断」窗口可实时查看采集/分析/渲染耗时与系统进程占用，并导出支持诊断包 ZIP（默认不含任何游戏截图）。

详见 [使用说明](docs/使用说明.md)、[诊断说明](docs/诊断说明.md) 与 [Android 原生开发](docs/安卓原生开发.md)。

---

## 复用与二次开发

如果你希望研究或复用「端侧游戏 HUD AI 识别」「DirectML/ONNX 混合推理」「零依赖 Android C++ NEON 神经网络推理」「模拟器截图采集 + 悬浮窗」或「替身 CD 计时状态机」，可直接从以下入口查阅。完整模块与专题索引见 **[`docs/INDEX.md`](docs/INDEX.md)**。

| 要解决的问题 | 已有实现 / 文档 |
| --- | --- |
| 开源 HUD AI 模型（M0 / M1 / M3，ONNX + NTM1） | [`models/`](models)、**[模型说明 `models/README.md`](models/README.md)** |
| Windows 端侧 AI 引擎、DirectML 调度、零分配裁切与单文件内嵌 | [`internal/neural`](internal/neural)、[`scripts/release/prepare-directml.py`](scripts/release/prepare-directml.py) |
| Android 零依赖 C++17 NEON / AVX 推理引擎与 JNI 边界 | [`android/app/src/main/cpp/src/neural`](android/app/src/main/cpp/src/neural)、[`android/app/src/main/cpp/include/nt/neural.h`](android/app/src/main/cpp/include/nt/neural.h) |
| Windows 计时器、设置、性能监控、倒计时音效与悬浮窗（Go / Fyne） | [`cmd/timer-app`](cmd/timer-app)、[`internal/ui`](internal/ui)、[`internal/sound`](internal/sound) |
| 纯代码 RGB 像素识别 / NCC 模板匹配 / 场景识别 | [`internal/engine/rgb`](internal/engine/rgb)、[`internal/match`](internal/match)、[`internal/scene`](internal/scene) |
| 替身事件与冷却计时状态机 | [`internal/app/timer.go`](internal/app/timer.go)、[`internal/ui/run.go`](internal/ui/run.go) |
| 本地 OCR 账号识别与自动认边 | [`internal/ocr`](internal/ocr)、[`internal/hudtext`](internal/hudtext) |
| MuMu / 雷电截图采集与多开实例接入 | [`internal/capture`](internal/capture)、[模拟器说明](docs/使用说明.md#模拟器与多开)、[雷电适配](docs/leidian-adapter.md) |
| Android 录屏采集、C++ 核心与原生悬浮窗 | [`android`](android)、[Android 原生开发](docs/安卓原生开发.md) |
| 特殊分辨率豆 / 头像区域校准 | [区域校准](docs/区域校准.md) |

这是完整应用而非可直接 `go get` 引入的公共 SDK；Go 核心位于 `internal/`。原创代码与自研 AI 模型权重遵循 [MITNC-1.0（MIT + NO CLAUDE）](LICENSE) 许可（对除 Anthropic / Claude 外的所有人保持 MIT 级别宽松授权），游戏素材与第三方组件须分别遵守 [第三方声明](THIRD_PARTY_NOTICES.md)。

---

## 开发与构建

### Windows 原生构建（发布与运行验收路径）

需要 **Go 1.26.10**（见 `go.mod`）、PowerShell 与 Windows x64 C/C++ 工具链（MSYS2 UCRT64 或 MSVC，`CGO_ENABLED=1`）：

```powershell
# 可选：拉取并校验官方 onnxruntime-directml 1.24.4（生成 models/directml/ 与单文件内嵌包）
python scripts\release\prepare-directml.py $env:TEMP\onnxruntime_directml-1.24.4-cp311-cp311-win_amd64.whl
# 可选：拉取并校验官方 sherpa-onnx Windows 离线语音运行库（Zipformer + Silero VAD + GTCRN）
python scripts\release\prepare-voice.py --windows

$env:TIMER_VERSION = "v0.4.1"
$env:CGO_ENABLED = "1"
.\build.bat
```

不执行 `prepare-directml.py` / `prepare-voice.py` 也可直接本地编译（内置 CPU INT8 模型开箱可用）。Linux 可通过 llvm-mingw UCRT 与 `scripts/fyne-diagnostics/prepare-linux.sh` 进行 PE 交叉编译验证，详见 [开发与发布](docs/开发与发布.md)。

### Android 构建与原生主机测试

```bash
# 原生 C++ Neural / JNI / 应用规则宿主测试
bash android/app/src/main/cpp/tests/neural_host_test.sh
bash android/app/src/main/cpp/tests/jni_host_test.sh
bash android/tools/appcheck/run.sh

# 拉取并校验 Android 离线语音运行库（Zipformer + Silero VAD + GTCRN）
python3 scripts/release/prepare-voice.py --android

# 构建未签名 Release APK（正式签名由 CI 的 android-sign 作业完成）
TIMER_VERSION=v0.4.1 ./android/gradlew -p android --no-daemon -Ptimer.unsignedRelease=true :app:assembleRelease
```

---

## 许可与声明

- **原创源码与自研 AI 模型权重**：[MIT + NO CLAUDE License (MITNC-1.0)](LICENSE)（`LicenseRef-MITNC-1.0`，源码与模型开放；除明确禁止 Anthropic / Claude 抓取、训练、评测与使用外，对其他所有人保留 MIT 级别自由使用、修改与分发权利；其中 `M3` 基于 Apache-2.0 的 `MobileNetV4-Conv-Small` 骨干微调）。
- **第三方组件与游戏素材**：游戏 HUD 模板/角色资料、PP-OCRv4 模型、ONNX Runtime、DirectML、VC++ 运行库等保留各自权利与条款，详见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
- 程序仅处理屏幕图像，不读取游戏内存，不注入或修改游戏，不上传任何游戏画面。
