# 开源端侧 HUD AI 模型（M0 / M1 / M3）| Open-Source On-Device HUD AI Models

本目录包含 **火影忍者手游替身计时器 `v0.4.0`** 自研并开源的全部端侧轻量视觉识别模型，面向《火影忍者》手游 HUD 实时解析设计，全部在本地离线推理、不上传任何截图：

- **桌面端（Windows x64）**：标准 ONNX（`INT8` CPU 量化版 + `FP32` DirectML GPU 加速版），通过 ONNX Runtime / DirectML 运行，支持 **混合（CPU+GPU）/ 纯独显 / 纯 CPU** 三档切换。
- **移动端（Android 12+）**：静态折叠为零依赖 **`NTM1`（FP16 权重）** 格式，总计仅 **6.98 MiB** 未压缩直映 APK，由项目自研纯 C++17 ARM64 NEON `8×12` FMLA / x86_64 AVX `6×16` 内核执行，不引入任何第三方推理框架。

> **许可说明（MITNC-1.0）**：本目录中的自研模型结构、权重文件（`.onnx` / `.ntm` / `avatar_gallery_128d*.bin`）、基准数据及配套推理代码采用仓库根目录 [LICENSE](../LICENSE) 的 **MIT + NO CLAUDE License（`MITNC-1.0` / `LicenseRef-MITNC-1.0`）**——除明确排除 Anthropic / Claude 及其关联方、爬虫、训练/微调/蒸馏/评测管线与产品外，对其他所有人保持 MIT 级别自由使用、修改与分发权限。其中 `M3` 以 `timm` 的 `MobileNetV4-Conv-Small`（Apache-2.0）为预训练骨干微调。游戏画面元素、角色名称及商标权利仍归各自版权方所有，详见 [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md)。

---

## 模型总览

| 模型 | 网络结构 | 核心任务 | 输入张量（NCHW，RGB `[0, 1]`） | 输出张量 | 桌面端体积 | 移动端体积（NTM1） |
| --- | --- | --- | --- | --- | --- | --- |
| **M0 · `SceneNetTiny`** | ~47K 参数纯深度可分离卷积 CNN（QAT） | 8 类 HUD 场景与弹窗门控（对局 / 训练场 / 暂停弹窗 / VS / 选人 / 结算 / 大厅） | `scene_rgb`: `[B, 3, 96, 160]` | `scene_logits`: `[B, 8]` | INT8 `88.5 KiB`<br>FP32 `195.5 KiB` | `96.8 KiB` |
| **M1 · `BeadNetV3`** | Inverted-Residual CNN + 纵向行注意力 + 可学习子像素槽位投影（QAT） | 6 槽位替身豆状态（亮/灭/不存在/未知）+ 3 类能量条纵移（`0 / 9 / 13 px`），支持动态 `Batch=2` | `bead_strip`: `[B, 3, 64, 192]` | `slot_logits`: `[B, 6, 4]`<br>`offset_logits`: `[B, 3]` | INT8 `1.00 MiB`<br>FP32 `3.44 MiB` | `1.73 MiB` |
| **M3 · `AvatarEmbedNet`** | `MobileNetV4-Conv-Small` + 128D L2 归一化嵌入头（Sub-Center ArcFace + DINOv2 蒸馏） | 242 位忍者开集头像匹配，严格 OOD 拒识，支持**免重训增量追加新忍者** | `avatar_rgb`: `[B, 3, 64, 64]` | `embedding_128d`: `[B, 128]` | INT8 `2.82 MiB`<br>图库 FP32 `121 KiB` | `5.07 MiB`<br>图库 FP16 `60.5 KiB` |

---

## 文件清单

```text
models/
├── m0_scene/
│   ├── hud_scene_int8.onnx           # M0 静态 INT8 量化模型（90,594 B，CPU 推理）
│   ├── hud_scene_fp32.onnx           # M0 FP32 模型（200,178 B，DirectML GPU 推理）
│   └── hud_scene_classes.json        # 8 类场景标签映射与输入规范
├── m1_beads/
│   ├── hud_beads_int8.onnx           # M1 静态 INT8 量化模型（1,025,498 B，CPU 推理）
│   ├── hud_beads_fp32.onnx           # M1 FP32 模型（3,611,977 B，DirectML GPU 推理）
├── m3_avatar/
│   ├── avatar_emb_int8.onnx          # M3 静态 INT8 量化模型（2,961,208 B）
│   ├── avatar_gallery_128d.bin       # 242 × 128 FP32 小端 L2 归一化原型矩阵（123,904 B）
│   └── avatar_gallery_128d.json      # 242 位忍者 ID 与中文名称索引（22,002 B）
└── mobile/                           # Android APK 零拷贝资产（assets/neural/，总计 6.98 MiB）
    ├── m0_scene.ntm                  # M0 NTM1（99,152 B，17 ops）
    ├── m1_beads.ntm                  # M1 NTM1（1,809,416 B，37 ops）
    ├── m3_avatar.ntm                 # M3 NTM1（5,320,696 B，59 ops）
    ├── avatar_gallery_128d_fp16.bin  # 242 × 128 IEEE-754 FP16 原型矩阵（61,952 B）
    ├── avatar_gallery_128d.json      # 忍者名称索引
    └── hud_scene_classes.json        # 场景类别索引
```

> Windows 单文件便携版 `timer-app.exe` 在构建时会打包 [`internal/neural/embedded/models.tar.gz`](../internal/neural/embedded/models.tar.gz)，并在 CI 中通过 [`scripts/release/prepare-directml.py`](../scripts/release/prepare-directml.py) 校验并内嵌官方 DirectML 运行库；仓库本身不提交微软 DLL。

---

## 独立模型发布、免重启热更新与历史版本保留

AI 模型与软件本体版本**完全解耦**，独立挂载在专用模型仓库的 GitHub / Gitee Releases，方便随新忍者与训练迭代高频更新，且 **GitHub 与 Gitee 均永久保留全部历史模型版本**（不删旧版）：

- **GitHub 独立模型仓库**：https://github.com/fangxiaobaiqaq1/naruto-substitute-models/releases
- **Gitee 国内模型镜像**：https://gitee.com/xiaobaiqaq/naruto-substitute-models/releases
- **版本号规范**：按日期编号 `mYYYY.MM.DD`（同日二次发布用 `mYYYY.MM.DD.2`），如首个基线版 **`m2026.12.18`**。
- **单次发布产物（每版合计仅 ~13.3 MiB）**：
  - `model-manifest.json`（含 `schema_version`、`model_version`、`min_app_version`、`desktop_format=onnx-v1`、`mobile_format=ntm1` 与双端包 SHA-256）
  - `naruto-models-desktop.tar.gz`（~6.8 MiB，仅含模型与图库，复用软件内置 DirectML 运行库）
  - `naruto-models-mobile.tar.gz`（~6.5 MiB，Android `NTM1` + FP16 图库）
  - `SHA256SUMS.txt`（全部附件 SHA-256 校验清单）
- **客户端热更新与历史回滚**：
  - Windows（`关于与更新 → AI 模型独立更新与历史版本`）与 Android（`主界面 → AI 模型独立更新 / 历史版本回滚`）均支持 Gitee / GitHub 双源检查、SHA-256 与最低软件版本兼容校验、**免重启热重载**；
  - 新下载的模型存放在独立版本目录（Windows：`%LOCALAPPDATA%\naruto-timer\models\versions\<tag>\`；Android：`filesDir/neural-models/versions/<tag>/`），**不会删除旧的历史版本或内置基线模型**，可随时离线切换任意已保留历史版本或一键恢复内置模型；若加载异常会自动回退原模型/内置模型。

---

## 输入预处理、ROI 几何与输出解码规范

所有模型均使用 **RGB 通道顺序**、**`[0, 1]` 线性归一化**（即像素值除以 `255.0`，`mean = 0, std = 1`），双线性缩放至目标分辨率并排布为 NCHW `float32`。

### 1. M0 · `SceneNetTiny`（全图场景与弹窗门控）

- **输入**：整帧游戏画面双线性缩放到 `160 × 96`（`[B, 3, 96, 160]`），不翻转。
- **输出类别**（对应 `hud_scene_classes.json`）：
  - `0`: `fight_duel`（决斗场对局）
  - `1`: `fight_training`（训练场对局）
  - `2`: `pause_dialog`（暂停/设置/退出等弹窗遮挡）
  - `3`: `vs_3v3`（3v3 开局 VS 界面）
  - `4`: `vs_swap`（死亡换人 VS 界面）
  - `5`: `pick_ban`（选人/禁用界面）
  - `6`: `result`（结算界面）
  - `7`: `lobby_other`（大厅/加载/其他非战斗画面）
- **门控与对局延续逻辑**：
  - `IsFight = (classID == 0 || classID == 1)`，`FightProb = P(fight_duel) + P(fight_training)`。
  - 当检测到 `pause_dialog` 等非对局遮挡时，立即保持旧计时不产生新扣豆事件，并在弹窗关闭后立刻触发 `M3` 头像复核。
  - 当旧版灰度场景模板因镜头抖动或特殊色豆画面微降时，引擎用当帧 `M0` 确认对局 + `M1` 双侧安全豆条进行 **AI 对局延续救援**，防止偶发掉线「待识别」。

### 2. M1 · `BeadNetV3`（替身豆与特殊能量条识别）

- **ROI 裁剪**：以未纵移的标准 4 豆框为基准执行非对称外扩——**内侧 `0.15`、外侧 `0.65`、上方 `0.25`、下方 `1.05`**（1600×900 参考 HUD 坐标为左 `[128, 82, 308, 140]`、右 `[1292, 82, 1472, 140]`），完整包住 9px / 13px 特殊能量条下移豆行及 6 豆角色全部槽位。
- **左右镜像约定**：**右侧玩家的豆条必须先做水平翻转（Horizontal Flip）**，确保槽位 `0` 始终最靠近头像、槽位递增方向远离头像。
- **架构特点**：`32 → 64 → 128 → 192` Inverted-Residual 主干 + 纵向行注意力（Vertical Row Attention，在 `H=4` 特征行上自适应抑制上方特殊能量条干扰）+ 可学习子像素投影（`W=24 → 6 slots`）。
- **输出解码**：
  - `slot_logits [B, 6, 4]`：每个槽位 4 分类——`0 = Dark（暗豆）`、`1 = Lit（亮豆）`、`2 = Absent（无此槽位，如 4 豆忍者的第 5/6 槽）`、`3 = Unknown（遮挡/模糊/不可判定）`。
  - `offset_logits [B, 3]`：豆行纵移预测——`0 = 0px（常规）`、`1 = 9px（如侠隐佐助、纲手、扉间等）`、`2 = 13px（如九喇嘛水门、百战鼬等）`。
- **严格安全门闩（宁可未知，绝不误扣）**：任意一个槽位预测为 `Unknown`，或任意槽位 `max_softmax_prob < 0.65`，即置 `Safe = false, LitCount = -1`，不向状态机提交扣豆事件。

### 3. M3 · `AvatarEmbedNet`（242 忍者头像特征匹配）

- **ROI 裁剪**：头像框四边外扩 `5%`（1600×900 参考坐标：左 `[44, 24, 132, 112]`、右 `[1468, 24, 1556, 112]`），缩放至 `64 × 64`；右侧头像同样先水平翻转以对齐左侧朝向。
- **匹配与开集拒识**：计算输出 128D 单位向量与 `avatar_gallery_128d` 中 242 个单位原型的点积（余弦相似度），仅当同时满足 **`Top-1 >= 0.72`** 且 **`Top-1 - Top-2 >= 0.08`** 时采纳匹配结果，否则拒识为未知。
- **零重训扩展新忍者**：无需重新训练模型，只需将新忍者官方头像送入 `M3`（原图与水平翻转图特征平均后再 L2 归一化），调用 [`AvatarGallery.AppendNinja`](../internal/neural/gallery.go) 或追加到 `avatar_gallery_128d.{bin,json}` 即可立刻生效。

---

## 实测推理性能与跨平台一致性

- **Windows 桌面端**（AMD Radeon RX 6750 GRE，1080p 对局实测，DirectML `Batch=2` + 零分配单趟定点裁切）：
  - 3 区域裁切（`M0` + 左右 `M1`）：`~0.46 ms`
  - `M1` 双侧 `Batch=2` DirectML 推理：`~1.70 ms`
  - 整帧「引擎分析」P50 延迟由 `36.13 ms` 降至 **`4.88 ms`**（提速 **7.4×**）
- **Android 手机端**（自研零依赖 C++17 `nt::neural` 引擎，ARM64 NEON `8×12` FMLA / x86_64 AVX `6×16` 预打包 GEMM）：
  - 相对 FP32 ONNX Runtime 的 1,000 组真实对局向量全量一致性校验：**100.00% 吻合**（`M0 250/250`、`M1 500/500`、`M3 250/250`，最小余弦相似度 `0.999980`）。
  - 宿主基准测试：[`android/app/src/main/cpp/tests/neural_host_test.sh`](../android/app/src/main/cpp/tests/neural_host_test.sh)。

---

## 快速上手（Python ONNX Runtime 示例）

```python
import numpy as np
import onnxruntime as ort
from PIL import Image

# 1) M0 场景识别 (160x96)
m0 = ort.InferenceSession("models/m0_scene/hud_scene_int8.onnx", providers=["CPUExecutionProvider"])
img = np.asarray(Image.open("frame.png").convert("RGB").resize((160, 96), Image.BILINEAR), dtype=np.float32) / 255.0
scene_logits = m0.run(None, {"scene_rgb": img.transpose(2, 0, 1)[None]})[0][0]
print("M0 class:", int(np.argmax(scene_logits)))

# 2) M1 替身豆识别 (192x64, 右侧需 img[:, ::-1, :])
m1 = ort.InferenceSession("models/m1_beads/hud_beads_int8.onnx", providers=["CPUExecutionProvider"])
strip = np.asarray(Image.open("left_bead_roi.png").convert("RGB").resize((192, 64), Image.BILINEAR), dtype=np.float32) / 255.0
slot_logits, offset_logits = m1.run(None, {"bead_strip": strip.transpose(2, 0, 1)[None]})
# 0=Dark, 1=Lit, 2=Absent, 3=Unknown
print("M1 slots:", np.argmax(slot_logits[0], axis=-1).tolist(), "offset_cls:", int(np.argmax(offset_logits[0])))
```

### 源码参考入口

- **Go 桌面端生产引擎 / 预处理 / 解码 / DirectML 调度**：[`internal/neural/`](../internal/neural)（[`engine.go`](../internal/neural/engine.go)、[`roi.go`](../internal/neural/roi.go)、[`decode.go`](../internal/neural/decode.go)、[`gallery.go`](../internal/neural/gallery.go)、[`ort_session.go`](../internal/neural/ort_session.go)、[`worker_windows.go`](../internal/neural/worker_windows.go)）
- **Android 零依赖原生 C++17 NEON / AVX 推理引擎**：[`android/app/src/main/cpp/include/nt/neural.h`](../android/app/src/main/cpp/include/nt/neural.h)、[`android/app/src/main/cpp/src/neural/`](../android/app/src/main/cpp/src/neural)（`gemm_fast.cpp`、`net.cpp`、`engine.cpp`）
