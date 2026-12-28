# Frontend E2E harness (2026-12-24)

本目录是 `task-4 frontend-e2e` 的脚本与运行痕迹。**最终采用的真实 E2E 方案**是：

- 本机启动 3 个同源反向代理（`qa_proxy.py`）：
  - `18996 → http://localhost:18002`（cluster，登录 / RBAC）
  - `18997 → http://localhost:18001`（WSL standalone 空库，可写）
  - `18998 → http://127.0.0.1:18000`（原有 standalone，15 连接，只读）
- 代理向 HTML 注入小脚本（`INJECT_JS`）：轮询 `/__qa/cmd`，在页面上下文执行 DOM/fetch 代码，把结果
  POST 到 `/__qa/result`；同时上报 console.error、window error、DOM 快照。
- 用 CUA 在**真实 Microsoft Edge** 窗口里打开代理 URL，做导航；通过 `logs/proxy/cmd.json` 投递命令。
- `qa_sink.py`：一个很小的落盘服务（QA 结果收集辅助）。

## 启动

```powershell
# 3 个代理 + sink（分别用后台进程）
python -u qa_proxy.py --port 18996 --upstream http://localhost:18002
python -u qa_proxy.py --port 18997 --upstream http://localhost:18001
python -u qa_proxy.py --port 18998 --upstream http://127.0.0.1:18000
python -u qa_sink.py
```

然后在 Edge（CUA 的 `edgeApp`，窗口 1920×1032）地址栏打开 `http://127.0.0.1:18998/connections` 等。

## 投递命令

`logs/proxy/cmd.json`：`{"id": 123, "code": "return document.body.innerText.slice(0,100);"}`
页面每 500ms 轮询 `/__qa/cmd?after=<sessionStorage.__qaLast>`，执行后结果追加到
`logs/proxy/results.jsonl`（`{"id":123,"ok":true,"value":...}`，超时发 `{"__timeout":true}`）。
命令 `code` 被包在 `async` 函数体内，可直接 `return`；可 `await fetch(...)`（同源，带页面 localStorage token）。
注意：同一个命令可能被执行两次（多个窗口各有注入实例），结果以第一条为准；页面导航会丢掉正在执行的命令。

## 文件

| 文件 | 说明 |
|---|---|
| `qa_proxy.py` | 同源反代（转发、记录 events.jsonl、注入 QA 脚本、`/__qa/cmd`、`/__qa/result`） |
| `qa_sink.py` | 结果落盘小服务 |
| `logs/proxy/events.jsonl` | 全量 HTTP 状态 + 浏览器事件（console.error、domcheck 等） |
| `logs/proxy/results.jsonl` | 页面内执行结果（route 快照、交互结果、缺陷证据） |
| `logs/proxy/cmd.json` | 最后一条命令 |
| `logs/route-tour.json` / `logs/tour-summary.txt` | 18000 22 路由 DOM 快照 / 可读摘要 |
| `logs/settings-check.json` | 设置 5 tab 与主题验证结果 |
| `logs/dom-findings.md` | 关键缺陷 DOM 原文证据（在 docs 报告目录） |
| `fe_harness.py`, `win_pipe_shim.py`, `_debug_*.py`, `explore.py` | **早期沙箱探测**：Playwright（Python）在 DSH 沙箱里无法启动浏览器（`spawn EPERM`、mojo `platform_channel` access denied 等）。保留作过程记录；最终流程不使用它们。 |
| `.qa-runtime/` | Edge 临时 profile（缓存级文件，可删） |

## 已知坑（复现时注意）

- 桌面**锁屏**时页面 `document.visibilityState=hidden`，后台 tab 的定时器会被节流，QA 轮询可能超时
  （`__timeout`）。用 CUA `edgeApp.launch()` 再开一个新窗口并导航，通道即可恢复；`window.show()` 无效。
- 截图（CUA/CDP）在锁屏下返回白屏，无法用于视觉验收（见 `docs/.../screenshots/_invalid-locked-session/README.md`）。
- 本轮结束后建议 kill 上面 4 个后台进程；不要动 18000/18001/18002 服务本身。
- 所有写操作只针对 18001（临时连接）与 18002（临时用户），已清理，见报告 §7。
