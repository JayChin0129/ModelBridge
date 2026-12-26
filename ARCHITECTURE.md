# ModelBridge 0.7.0 架构与原理

单个 Windows x64 可执行程序兼任配置工具和 MCP 服务。Codex 按配置启动 `modelbridge.exe serve`，双方用标准输入输出交换 MCP 消息。服务不需要监听本地端口。

```mermaid
flowchart TD
  U[用户] --> C[Codex 规划与验收]
  C <-->|MCP stdio| S[ModelBridge 任务调度]
  S --> P[项目策略与精确文件清单]
  P --> W[内存快照和临时 Git worktree]
  W <-->|受限工具与 HTTPS SSE| D[DeepSeek API]
  W --> R[本地差异和测试审批]
  R -->|失败诊断 最多两轮| W
  R --> C
  C --> A[申请应用完整摘要]
  U -->|本机确认| A
  A --> G[核对权限 目录身份 原文件]
  G --> F[逐文件写回]
```

## 代码地图

| 层 | 主要文件 | 职责 |
|---|---|---|
| 入口与安装 | main.go、init.go、install.go、wizard_windows.go | 命令、原生配置窗口、凭据、Codex 注册、Skill 安装与握手 |
| 授权与快照 | projects.go、guard.go | 目录身份、读写策略、敏感文件、快照与差异 |
| 任务调度 | tasks.go、assist.go、engine.go | 排队、并发、取消、发现、工具循环、草稿续作 |
| 远程推理 | api.go、budget.go | 固定 HTTPS 接口、流式响应、请求上限与估算阈值 |
| 局部编辑 | edits.go、patch_input.go | 代码概要、分段读取、精确替换、测试基线保护 |
| 检验与提交 | baseline.go、presets.go、review.go、approval_windows.go、isolation.go | 独立测试副本、摘要、增量、弹窗、冲突检测和写回 |
| 用量与验证 | stats.go、validation/compare.py、*_test.go、smoke.py、codex_smoke.py | 本地计量、配对实验、离线回归与客户端接入 |

## 决策和数据流

1. Codex 在对话中判断任务是否值得委派。小改、敏感逻辑、系统设计和疑难故障由 Codex 处理。工具存在不代表一定被选择。
2. 本机将项目策略与精确任务清单取交集。可选的本地候选查询只返回少量路径。真实委派会发送任务、文件清单、工具取用的文本与经允许的诊断，用户应先认可外发范围。
3. DeepSeek 在受限工具循环中读取、搜索和修改草稿。临时 worktree 使用独立仓库。原项目的工作树、索引和历史不直接交给模型。工具循环留在服务内，Codex 可以通过一次请求等待一组任务，遇到审批先返回。
4. baseline.go 从原始快照识别本次预设的验收入口。重新组合当前实现和原有测试，先运行原有预设，再验证变更后的测试。若两份副本相同则跳过重复执行。每项测试独立确认，失败可交回修复。测试通过仅说明所选命令通过，仍需检查断言覆盖。没有测试的修改标记为 generated。
5. Codex 可在已审过父草稿时让服务比较两种差异的响应大小。取回差异后，核实测试、风险与需求，用户同意后申请应用。摘要覆盖原始与最终快照。写回前本机重新核对已读文件及授权，冲突即停。出现文件替换错误时尝试回滚，跨文件操作不具备断电原子性。

## 委派中的纠错

ModelBridge 在本地核对搜索范围、记录已见草稿的摘要，区分新改动和反复切换。对指定共享函数的任务，先在可见只读文件中确认声明，在运行测试或返回草稿前检查调用形式。可纠正的问题留在 DeepSeek 工具会话内，Codex 只收到纠错次数和任务结果。范围外访问仍被拒绝，操作上限见 [安全边界](SECURITY.md)。

## 技术栈

- Go 1.27.5、官方 MCP Go SDK、JSON-RPC、stdio。
- Win32 对话框、Credential Manager、Windows Job Object、os.Root、SHA-256。
- Go net/http、HTTPS、SSE、DeepSeek Chat Completions 工具调用。
- Git orphan worktree、go-difflib、Go AST、正则与字面检索。
- 可选 Node.js 24、TypeScript、Vite、Vitest 和 Go 测试预设。
- PowerShell 构建打包、Python 离线验证、GitHub Actions Windows 工作流。

项目配置与统计采用本地文件，草稿随服务进程保留。无数据库、常驻 Web 服务或默认遥测。具体限制见 [SECURITY.md](SECURITY.md)。
