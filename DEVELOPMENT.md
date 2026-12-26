# ModelBridge 0.7.0 开发与构建

Windows x64，Go 1.27.5、Git、Node 24、Python 3.10+，原生接入测试需要 npm 安装的 Codex CLI。源码目录执行：

~~~powershell
./build.ps1
python smoke.py
python codex_smoke.py
python validation/test_compare.py
./package.ps1
~~~

构建校验模块、运行 vet 和 Go 测试，缺少前端样例依赖时用锁文件安装。构建只生成 release/v0.7/modelbridge.exe，不替换根目录程序。打包脚本仅包含指定文件。日常回归不传 --live，不运行付费 benchmark.py。架构见 [ARCHITECTURE.md](ARCHITECTURE.md)。


## Reproducing the local checks

Run the commands above in PowerShell from the repository root. The first build downloads Go modules and the locked npm dependencies for the test fixtures. Model inference is disabled in the default test commands. The Codex smoke test uses a disposable profile. Never run tests against a production workspace.

The optional benchmark.py --live sends synthetic examples to DeepSeek, bills the configured account and writes local metrics under release/. It does not measure Codex quota. See docs/measurement.md for the separate matched comparison protocol.

Use synthetic fixtures in contributions. Include a failing regression test when changing the delegation loop, scope checks or write-back behavior. Keep credentials, private project rules and transcripts outside the repository.
