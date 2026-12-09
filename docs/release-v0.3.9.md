# v0.3.9 · 修复 Windows 便携版「重启并更新」报错（ERROR_GEN_FAILURE）并加固自更新流程

官网（下载、教程）：https://hy.312166.xyz · BUG 反馈 QQ 群：1109044204

## 修复：Windows 便携版点击「重启并更新」弹出 `A device attached to the system is not functioning.`

- **现象**：在 Windows 10/11 使用便携版 `timer-app.exe` 从旧版点击「重启并更新」后，弹出错误 `A device attached to the system is not functioning.`（`ERROR_GEN_FAILURE`，31），重新打开仍是旧版本。
- **原因**：
  1. 旧版主程序在 `PrepareRestart` 启动 `updater.exe` 后立即退出，没有等待更新助手完成启动与身份校验；而更新助手在调用 `OpenProcess` 之前需要先对新版、助手与旧版三个 EXE 做完整 SHA-256 校验（加上新拷贝 EXE 首次启动可能触发 Defender / 杀软扫描），旧进程往往在助手查路径前已经退出。
  2. 当旧进程已退出但系统中仍有外部组件（如杀软、资源管理器等）持有其句柄时，`OpenProcess` 仍会成功返回句柄，随后调用 `QueryFullProcessImageName` 会返回 `ERROR_GEN_FAILURE (31)`，导致更新直接中止。
- **修复**：
  - **握手同步**：`PrepareRestart` 与 `updater.exe` 通过会话内随机命名事件（`Local\naruto-timer-update-ready-*`）同步；助手先完成计划校验、打开旧进程句柄并核验镜像路径后再发出就绪信号，主程序收到信号后才退出。若助手在校验阶段异常退出或超时，主程序保持打开并在「关于与更新」中直接展示具体错误。
  - **僵尸进程句柄兜底**：助手打开旧进程句柄后、以及 `QueryFullProcessImageName` 返回错误时，均通过 `WaitForSingleObject(h, 0)` 检查进程是否已退出；若已处于退出状态则直接放行继续替换。
  - **文件锁退避重试**：旧程序刚退出时，针对杀软/系统索引短暂占用导致的 `ERROR_ACCESS_DENIED` / `ERROR_SHARING_VIOLATION` / `ERROR_LOCK_VIOLATION`，对备份清理、替换重命名和失败回滚增加短暂退避重试。
  - **可定位的错误上下文**：为打开进程、查询路径、写入临时文件、校验、清理备份与替换安装等步骤补充清晰上下文，方便在 `last-update.json` 与弹窗中直接定位。

## 验证

- `go test -v ./internal/updates/...`、`go vet ./internal/updates/...` 通过（新增 `ReadyEvent` 格式校验测试）。
- `GOOS=windows GOARCH=amd64 go vet ./internal/updates/...` 与 Windows 测试包交叉编译通过（新增僵尸进程句柄、`ReadyEvent` 握手顺序、瞬态文件锁重试单测）。

## 升级说明

- **Windows 10/11 x64**：在软件「关于与更新」内升级，或下载 **v0.3.9** 的 `timer-app.exe` / 完整工具 ZIP，退出旧程序后替换并启动新版即可（注：本次自更新修复在升级到 **v0.3.9** 之后的后续版本更新中生效；若当前旧版受该问题影响，可退出后手动替换本次 EXE）。
- **Android**：在应用内检查更新，或下载 `naruto-timer-universal.apk` 直接覆盖安装（同签名证书，版本号 `309` > `308`，保留原有设置）。
