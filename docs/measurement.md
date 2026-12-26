# 如何测量 Codex 用量

现有 `stats` 只统计 DeepSeek 和本地状态。0.4 将 completed、generated_only、untested_changes、tested、test_passed、applied 分开。test_pass_rate 的分母是明确报告 passed 或 failed 的任务数，未测不计通过。applied 也可能未经测试。

可在源码目录用 `python validation/compare.py trials.csv` 比较手动整理的匿名数字。脚本不读取会话、全局配置或账单，不外发内容。不提供日志文件，只提供下列列名的数字表。示例为虚构数据。

```csv
trial,mode,accepted,first_pass,input,output,repairs,seconds,usd
1,direct,1,1,6000,500,0,90,0
1,bridge,1,0,3000,400,1,120,0.02
```

同一 trial 的两组使用相同项目起点、任务、模型和验收条件。direct 表示 Codex 独立执行，bridge 表示通过 ModelBridge。accepted 和 first_pass 分别表示最终验收和首次通过，使用 0 或 1。input、output 只填 Codex 的同口径用量，包含找文件、审查、失败和接管，缓存命中不要重复加。usd 仅记录 DeepSeek 成本，注明采用同口径的估算还是账单。未知用量时不要填零或据此下结论。

建议先用六类各五项任务做配对试验，覆盖组件、单测、重构、国际化、修复、多文件实现。随机执行顺序，独立会话，保留失败记录，重复主要场景并使用独立验收测试。每个验收任务的 Token 等于全部尝试总量除以最终验收数。零验收返回 null。另行比较首次通过率、总耗时、返工和错误写回。Token 变化不能直接换算成 Plus 五小时剩余额度。
