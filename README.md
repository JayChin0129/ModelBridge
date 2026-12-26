![ModelBridge — Delegate the code. Review the patch.](docs/modelbridge.svg)

[**Download for Windows x64**](https://github.com/JayChin0129/ModelBridge/releases/tag/v0.7.0) · [中文指南](README.zh-CN.md) · [Architecture](ARCHITECTURE.md) · [Security](SECURITY.md) · [Test results](TEST_REPORT.md)

# ModelBridge

ModelBridge is a local MCP server that lets **Codex delegate a coding task to DeepSeek**. Codex sets the scope and reviews the patch. DeepSeek works through the file edits and test failures. You decide what reaches your working tree.

Built in Go for Windows x64. One executable runs the setup wizard and the stdio server. No listening port or hosted intermediary.

## Try it on a React component

Suppose your settings screen supports English and Chinese. You want a French title without changing the theme or the fallback language.

> In the Demo project, use ModelBridge. I authorize sending Settings.cjs and this request to DeepSeek. Add French support for the title. Keep English as the fallback and preserve dark mode. Show me the patch before applying.

An illustrative change to the [included example](example/Settings.cjs) looks like this.

```diff
- const title = language === 'zh' ? '用户设置' : 'Settings';
+ const title = language === 'zh' ? '用户设置'
+   : language === 'fr' ? 'Réglages' : 'Settings';
```

The original file stays untouched during delegation. If you also authorize the existing `test.cjs` as read-only and approve `node-test`, ModelBridge runs it in a separate copy. Those tests cover English and Chinese. **A reviewer still needs to verify French.** This distinction drives the design of the [test baseline](baseline.go).

## Quick start

1. Install Git for Windows and the native Codex CLI. Extract the [v0.7.0 release](https://github.com/JayChin0129/ModelBridge/releases/tag/v0.7.0) to a permanent folder.
2. Double-click `modelbridge.exe` or run the command below. Choose a trusted project, paste your DeepSeek key into the masked Windows dialog and approve a narrow file scope.
3. Confirm Codex registration. Reopen the project in a new Codex session and ask it to call `deepseek_status` for that project. An empty list is fine. This check uses no paid inference.

```powershell
.\modelbridge.exe init "D:\Projects\Demo"
```

The key is stored in **Windows Credential Manager**. Never paste it into a prompt or a repository. DeepSeek receives the task and selected content over HTTPS and bills your account separately. The project skill is optional. Delegation depends on the active session and project rules.

## What happens to a patch?

| Step | Engineering decision | Source |
|---|---|---|
| Scope | Check directory identity, path policy and the exact read/write set before taking a snapshot. | [Projects](projects.go) · [Guards](guard.go) |
| Delegate | Keep search, edits and bounded corrections in the local tool loop. Track usage across continuations. | [Engine](engine.go) · [Budget](budget.go) |
| Verify | Run approved presets against original tests first. Allow up to two implementation repairs after a failure. | [Baseline](baseline.go) · [Presets](presets.go) |
| Review | Inspect summaries, individual files or changes since a previously reviewed draft. | [Review](review.go) |
| Apply | Require local confirmation, then recheck permissions and original file contents. A conflict stops the write. | [Write-back](isolation.go) |

**A working copy is not an OS sandbox.** Tests can run with your permissions. Review the code and dependencies before approving them. A multi-file write can fail partway through. Keep a clean Git checkpoint. [Read the trust boundaries](SECURITY.md).

## Does delegation save Codex usage?

In [three paired experiments](TEST_REPORT.md#codex-usage-pilot), both paths passed the same 1,200 synthetic checks. Codex generated fewer output tokens with delegation (961 vs. 1,393), while total tokens including cached input increased (312,968 vs. 198,534). Extra review turns mattered. These results do not establish a reduction in subscription quota.

For a small fix, direct editing is often simpler. Try delegation when the task has a clear interface and an independent way to check the result.

## Build and contribute

```powershell
./build.ps1
python smoke.py
python codex_smoke.py
python validation/test_compare.py
```

The build verifies Go modules, runs vet and tests, and produces `release/v0.7/modelbridge.exe`. The default checks use synthetic fixtures and no paid inference. See [development setup](DEVELOPMENT.md), [MCP reference](MCP.md) and [MIT license](LICENSE).
