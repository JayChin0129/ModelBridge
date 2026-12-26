# ModelBridge 0.7.0 · 高级用法

初次使用见 [中文指南](README.zh-CN.md)。新向导配置默认提供 8 个 MCP 工具。旧配置可通过 `lean on` 切换，重新打开会话生效。兼容模式另有 6 个按任务类型拆分的工具及 result 别名。

| 工具 | 约束与用途 |
|---|---|
| deepseek_delegate | 明确 task、project、files、read_only、requirements、acceptance、tests。编辑必须指定 files，其他文件只读 |
| deepseek_status | 按 id、ids 或项目查询。指定 id 或 ids 时 wait_seconds 共用一个最长 45 秒的等待期限 |
| deepseek_continue | 同进程未应用草稿，沿用范围和测试。最多三层，生成新 ID，重新计费 |
| deepseek_diff | summary、full、delta、auto，支持 file 筛选和 UTF-8 字节分页 |
| deepseek_apply | 同进程任务 ID、完整状态 digest 和本机审批 |
| deepseek_cancel | 请求取消，不能撤回已发出的请求或已写回的内容 |
| deepseek_stats | 跨项目用量与估算，精简模式不带最近任务清单 |
| deepseek_ask | 直接外发用户明确允许的文本，无文件工具或历史上下文 |

## 复用共享逻辑

委派单个 JS、CJS、MJS 或 TS 实现文件时，如果已知必须调用的共享函数，可加 required_calls。默认关闭，沿用原有授权和续作范围。示例仅适用于用户允许外发的文件。

~~~json
{"task":"实现订票，批量分配座位并计算总价","files":["book.js"],"read_only":["seats.js","price.js"],"required_calls":["seats","price"]}
~~~

最多 8 个不重复的简单名称。只支持可见只读文件内的具名 function 声明。工具在发请求前检查定义，草稿完成时检查调用形式和同名声明。漏调时先让模型自行修改一次，仍有问题则交还 Codex。此检查使用词法扫描，不能识别实际绑定、参数或死代码，正则、模板字符串、别名和复杂类型可能引发误判。需要独立行为测试。其他语言仍用 requirements、acceptance 和项目测试。

## 本地候选查询

只有用户已另行启用目录发现时，才可查找该范围内的候选项。用户通过 `project discover Demo src/ui tests/ui` 替换授权目录列表，目录不加末尾斜杠。省略全部目录则撤销。项目读权限和禁区仍有效。

```json
{"project":"Demo","task":"查找设置组件","scope":"src/ui","find":["Settings"],"preview_only":true}
```

只返回匹配路径，最多 8 个。不访问 API Key，不调用模型。一次查询单个启用目录，字面匹配，扫描约 600 个条目和 4 MiB，候选单文件最多 128 KiB。有遗漏的可能。真实委派若使用 scope/find，匹配项可作为只读材料发往远程。只想发送精确清单时请省略 scope/find。

## 真实委派示例（可能收费）

```json
{"project":"Demo","type":"code","task":"补充法语标题","files":["src/ui/Settings.tsx"],"read_only":["src/ui/labels.ts"],"acceptance":["保留现有语言与默认回退"],"wait_seconds":30,"max_usd":0.1}
```

每条草稿链最多 40 次 API 请求，含续作分支和网络重试。可选 max_usd 在下一次请求前核对估算上界，达到阈值或用量未知时停止。单次费用可能越过阈值，不能作为硬性账单上限。不同任务链独立计量。wait_seconds 只影响等待，不延长执行时限。

## 原有测试与返工

例如在已获授权的 Demo 项目委派金额修复，保持验收入口只读。此操作可能收费，执行前会弹窗。

~~~json
{"project":"Demo","task":"修复金额分摊，保留输入顺序","files":["money.cjs"],"read_only":["test.cjs"],"tests":["node-test"],"wait_seconds":30}
~~~

- node-test 识别根目录 test.cjs，go-test 识别 *_test.go，vitest 识别常见 .test 或 .spec 的 JS、TS 文件。仅使用本次清单内已存在且非空的文件，不扫描额外目录。只读入口不交给远程文件工具。需要修改测试时应明确列在 files，模型将能够读取目标测试，原有断言仍须保留。
- OriginalPresets 是匹配的预设，Baseline 表示这组原有测试的运行状态。none 表示未识别到原有测试，pending 表示尚未完成。passed 只表示预设退出成功，不等于独立覆盖了每个用例。Test 代表整轮结果。FailedPreset 标明未通过的预设。不要仅凭 Baseline=passed 就写回。
- 每次测试分别确认。原有测试审批期间，用 deepseek_diff 获取本次实际将执行的差异，stage=original_tests，预览没有写回摘要。测试失败后冻结测试，最多返工两次。拒绝、执行不可用或超时会停止，不放宽权限。

## 等待与验收

独立任务一起提交后用 deepseek_status 查询，例如 {"ids":["任务甲","任务乙"],"wait_seconds":30}。全部完成、任一任务等待本机批准或到达期限时，返回所选任务的当前状态。仅传项目名直接查询。批查遇到 MoreSummary，可用单个 id 查看更完整的审查结果。Check 提示识别到测试文件改动，请独立核对已有样例和反例。

## 审查和测试

- 小任务直接取完整差异。大范围变更先取 `{"id":"任务ID","view":"summary"}`，本地返回文件、增删行数、测试文件标记和执行状态。它无法判断业务风险。
- 通过 `file` 取单个文件。整份补丁可指定 `limit` 为 4 至 65536 字节，下一次把 next_offset 填入 offset。省略 limit 兼容旧版完整返回。
- 已实际审过父草稿时，首个请求可用 view=auto。服务比较完整差异和增量差异的 JSON 字节数，包含增量需要的最终文件清单。父稿不可用或同样长时返回 full。它不估算 Token。需要分页时，后续请求沿用返回的 view 值和 next_offset，不要再次指定 auto。单文件请使用 full 或 delta。
- 若直接父草稿仍在同一服务且已完整取回，可选 `view:"delta"`。返回父草稿至新草稿的差异，首页附完整最终文件清单，父版本不可用时改取 full。
- 仅在整份补丁或合格增量连续取完后返回 digest。摘要、单文件及测试审批期间的预览均不能直接申请写回。取回不等于人工审查。
- `project tests Demo node-test` 替换测试预设。另有 go-test、go-vet、gofmt、typescript、vite、vitest。node-test 固定执行根目录 test.cjs，须加入授权和任务清单。未配置时不自动运行。
- generated 仅生成，success 表示任务流程成功，applied 才表示写回。拒绝或冲突后停止。不要根据模型摘要判断通过。
