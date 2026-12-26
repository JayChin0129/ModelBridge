# ModelBridge 0.7.0 验收记录

Windows x64。构建、go vet、Go 全量回归、smoke.py、codex_smoke.py 与 validation/test_compare.py 通过。新增模拟用例验证错误搜索参数的纠正、越界路径与隐藏测试拒绝、复用检查触发返工及失败交还。模拟任务在第 22 轮完成，无进展时仍在第 20 轮终止，有进展最多 26 轮，来回切换草稿不能清除重复调用记录。

### 真实 DeepSeek 抽测

使用独立配置、合成票务文件和 deepseek-flash。通过 MCP 获取草稿后，在独立 V8 环境执行，对照本地 Python 计算结果，检查输入是否被修改。未将参考实现、验收数据或仓库源码交给模型。每个任务的每轮样本都是一批请求，包含空输入、边界值及重复标识。

| 入口 | 工作 | 独立验收 | 模型请求 |
|---|---|---:|---:|
| 新版 MCP 服务 | 批量订票、连续座位、折扣及去重 | 1500/1500 | 4 |
| 新版 MCP 服务 | 手续费、重复退款和时间边界 | 1500/1500 | 3 |
| Codex app-server 调用委派 | 新草稿，另一批订票输入 | 1500/1500 | 4 |
| 同一 Codex 线程续作 | 新增营收汇总，重用上一行输入 | 1500/1500 | 5 |

首批两项在独立运行时记录到选座 5584 次、定价 2245 次、手续费 3919 次。实际生成均未触发纠错，Codex 没有代改草稿。共 16 次推理请求，输入 25414、输出 2123 Token。按测试配置和缓存统计估算合计 0.002358 至 0.004716 美元，实际收费以账单为准。临时数据已清理。

### 结果限制

均为 generated 草稿。此次真实请求未使用内置测试审批或写回，失败后修复由模拟网络回归覆盖。原生测试由脚本调用 Codex 工具入口，未测模型自主决定委派的频率。续作补丁由完整 731 字节变为增量 693 字节，不能据此推断 Codex 额度节省。该批次没有直做对照，未做竞态检测或真实业务项目长期测试。

## Codex usage pilot

Three paired tasks ran in six separate Codex sessions. Both paths received the same business requirements and were checked against the same independent V8 test cases for each pair. All six drafts passed the first external check. The delegated sessions used a local helper to call the v0.7 MCP server and return the draft for review. No user project was changed.

| Task | Checks per path | Codex direct tokens | Codex with bridge | Direct output | Bridge output |
| --- | ---: | ---: | ---: | ---: | ---: |
| Price rounding | 500 | 74,292 | 64,120 | 300 | 164 |
| Partial refunds | 400 | 75,012 | 180,225 | 446 | 559 |
| Inventory allocation | 300 | 49,230 | 68,623 | 647 | 238 |
| Total | 1,200 | 198,534 | 312,968 | 1,393 | 961 |

Totals include cached inputs. Direct sessions used 180,487 cached and 16,654 uncached input tokens. Delegated sessions used 301,532 cached and 10,475 uncached input tokens. DeepSeek handled 28 requests. Its tokens are separate. Supervising the experiment is excluded from both paths.

Startup work and cache hits differed. An authorization clarification during the refund run added turns. Inventory used matched startup instructions and took 26.5 seconds directly versus 45.4 seconds via delegation. These are single observations on synthetic inputs. They cannot establish a subscription quota reduction. No raw session logs are distributed. See [measurement protocol](docs/measurement.md).
