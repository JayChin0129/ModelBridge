# ModelBridge 0.7.0 使用指南

让 Codex 拆解需求、审查结果，把范围明确的实现、测试和局部修复交给 DeepSeek。适用于 Windows x64。需要可用的 Codex CLI、支持 orphan worktree 的 Git 和自己的 DeepSeek API Key。测试工具按项目选装。

[下载 Windows x64 版](https://github.com/JayChin0129/ModelBridge/releases/tag/v0.7.0) · [English](README.md) · [实测与限制](TEST_REPORT.md)

## 首次使用

**解压到固定位置，双击 modelbridge.exe，选择项目文件夹。** 选择目录不会直接授权。核对后在向导中配置，重新打开 Codex 即可。

如果习惯使用 PowerShell，也可以在解压目录执行一条命令，把示例路径改成你信任的项目。

```powershell
.\modelbridge.exe init "D:\Projects\Demo"
```

若已把程序目录加入 PATH，在目标项目目录运行 `modelbridge init` 即可。无需手动编辑 TOML 或 JSON。

1. 在 Windows 窗口粘贴一次 API Key，可临时显示。已有可用格式的密钥会直接复用。密钥保存在 Windows 凭据管理器，不要粘贴到 Codex 对话。
2. 核对项目路径和可读写范围，如 `src/, tests/, README.md`。目录需带末尾斜杠。只有明确需要时才填 `./`，它覆盖整个项目的允许文件。禁区仍有效。勾选外发并核对范围后才授权，测试选项默认关闭。
3. 可选注册 Codex 和安装项目 Skill。变更注册前会再次显示配置文件路径并备份原文件。已有同名 Skill 不覆盖。新配置默认精简模式，原配置保持不变。
4. 重新打开目标项目并新建 Codex 会话。可以先说“只通过 ModelBridge 的 deepseek_status 查询项目 Demo，别调用付费接口”。空列表代表当前进程没有任务。
5. 实际委派时可说“使用 $modelbridge，我允许把 Demo 的 src/Settings.tsx 和 tests/Settings.test.tsx 发给 DeepSeek。补充法语，保留现有语言。先给我变更摘要，不要写回。”请替换项目名和路径。

**首次配置不发起付费验证。** 本地握手成功表示 MCP 可用，不能证明余额、密钥有效性或每次都能触发委派。DeepSeek API 单独计费。工作副本中的测试可能以你的账户运行代码和联网，请检查弹窗中的差异与依赖后再决定。

## 如何知道协作生效

任务完成时，核对 DeepSeek 做的修改、Codex 独立检查的结果和写回状态。例如，界面翻译任务可以由 DeepSeek 翻译，Codex 复核占位符和回退逻辑。审批窗口使用本地记录显示本次草稿的模型、请求数、估算费用和验证状态。测试文件有改动时，请另外确认断言能识别已知错误。

项目 Skill 只在 Codex 当前会话可以发现它且项目规则允许时提供委派指导。不会替你更改 Codex 主模型。没有调用 DeepSeek 时不会产生此次委派费用。

## 自动验收和返工

在已授权的项目里，可以直接对 Codex 说“修复金额分摊。允许将 money.cjs 交给 DeepSeek，保留原有 test.cjs 做本地验收。用已授权的 node-test 验证，先别写回。”

ModelBridge 只运行本次明确选择的预设。识别到已有验收入口时，先在临时副本里用原有测试验证最新实现。若还改了测试，再运行包含新增断言的完整草稿。两个版本相同时只执行一次。每次执行前都要在本机核对并确认。

测试失败后，DeepSeek 可根据获准发送的脱敏诊断修正实现，最多两轮。每轮重新验证。只有测试文件可写时，失败直接交回 Codex。没有可识别的原有测试时会标明，不把模型新写的测试算作独立验收。通过仅说明预设命令成功，断言是否覆盖真实需求仍由 Codex 核对。

## 已注册旧版

处理旧会话的草稿并退出 Codex。如果源码目录已有旧的根目录 EXE，请在独立 PowerShell 中运行 `.\activate-v07.ps1` 备份并换入已构建的新版。也可加 `-Project "D:\Projects\Demo"` 随后启动向导。使用解压包时，退出旧服务后将旧 EXE 备份并在原注册路径替换，避免两个不同路径争用同一注册名。启动新版后再打开 Codex。向导保留同名 Skill。若有自定义规则，请核对差异后手动合并新规则。

## 常用操作

| 命令参数 | 用途 |
|---|---|
| `doctor --offline` | 不访问凭据，不调用模型，检查注册、本地工具和 Git |
| `doctor` | 额外检查专用凭据是否存在、项目和测试依赖 |
| `doctor --live` | 用户主动发起可能收费的在线探测 |
| `setup` | 重新填写专用密钥，终端隐藏输入 |
| `project info Demo` | 查看已登记的读写范围、发现目录与预设 |
| `project disable Demo` | 停用项目，不删除项目文件 |
| `project remove Demo` | 移除项目授权，重新授权可用 init |
| `stats --week` | 查看本周 DeepSeek 用量、费用估算及验证状态 |
| `uninstall` | 确认后移除匹配的 MCP 注册 |

所有参数前加 `.\modelbridge.exe`。卸载不会自动删除项目规则、密钥、备份或统计。删除前核对项目下的 `.agents/skills/modelbridge` 是否为本工具安装的副本。专用凭据可在 Windows 凭据管理器删除 `ModelBridge/DeepSeek/v1`。本地数据位于 `%LOCALAPPDATA%\ModelBridge`，备份位于原 Codex 配置旁。

[架构与原理](ARCHITECTURE.md) · [高级用法](MCP.md) · [安全边界](SECURITY.md) · [验证记录](TEST_REPORT.md)
