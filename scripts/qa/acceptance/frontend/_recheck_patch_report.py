#!/usr/bin/env python3
"""One-shot report correction for the 2026-12-25 lead recheck (F-01/F-03/F-08 withdrawn)."""
import os

ROOT = os.path.normpath(os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "..", ".."))
REPORT = os.path.join(ROOT, "docs", "qa", "acceptance-2026-12-24", "frontend", "report.md")

with open(REPORT, encoding="utf-8") as f:
    s = f.read()
orig = s


def rep(old, new, n=1):
    global s
    c = s.count(old)
    assert c == n, f"count={c} expected {n} for: {old[:90]!r}"
    s = s.replace(old, new)


# ---------- header / conclusion ----------
rep("- 执行时间：2026-12-24 18:06 – 18:33（Asia/Shanghai）\n",
    "- 执行时间：2026-12-24 18:06 – 18:33（Asia/Shanghai）；复核订正：2026-12-25 09:19 – 09:30（Asia/Shanghai）\n")

old_table = """| 分组 | 通过 | 失败 | 小计 |
|---|---:|---:|---:|
| A 路由/页面加载（18000，22 URL） | 19 | 4 | 23 |
| B 连接表单 CRUD（18001，空库） | 7 | 1 | 8 |
| C 登录 / 退出 / 账号 / RBAC（18002） | 12 | 2 | 14 |
| D 设置（5 tab + 主题） | 5 | 0 | 5 |
| E 响应式（同源 iframe 视口） | 1 | 2 | 3 |
| **合计** | **44** | **9** | **53** |

- **缺陷 8 个：P1×1、P2×2、P3×5**（详见 §4）。
"""
new_table = """| 分组 | 通过 | 失败 | 不成立/待复核 | 小计 |
|---|---:|---:|---:|---:|
| A 路由/页面加载（18000，22 URL） | 19 | 2 | 2 | 23 |
| B 连接表单 CRUD（18001，空库） | 7 | 1 | 0 | 8 |
| C 登录 / 退出 / 账号 / RBAC（18002） | 12 | 1 | 1 | 14 |
| D 设置（5 tab + 主题） | 5 | 0 | 0 | 5 |
| E 响应式（同源 iframe 视口） | 1 | 2 | 0 | 3 |
| **合计** | **44** | **6** | **3** | **53** |

- **有效缺陷 5 个：P2×1、P3×4**（F-02、F-04、F-05、F-06、F-07，详见 §4）；对应 6 个 FAIL 检查项：C-11、RT-20、RT-22、B-07、E-02、E-03。
"""
rep(old_table, new_table)

anchor = "- **视觉未验证**：验收期间 Windows 桌面会话被锁定，页面 `document.visibilityState === \"hidden\"`，CUA 截图与 CDP 截图都是锁屏白屏 → `screenshots/_invalid-locked-session/` 里的图**不能作为证据**。所有“页面显示”结论来自 innerText / DOM / computed style / 网络记录，不是像素级视觉。\n"
addition = anchor + """
### 1.1 2026-12-25 复核订正（重要）

首版于 2026-12-24 18:33 冻结，当时 Windows 桌面会话被锁定、页面 `document.visibilityState === "hidden"`。主控在 12-25 用**可见页面**（Python Playwright + Edge 157 headless，1440×900）和**直连 WebSocket** 独立复核，确认以下 3 条首版结论不成立，已从有效缺陷/FAIL 中剔除：

| 原条目 | 首版结论 | 复核实情 | 订正后 |
|---|---|---|---|
| F-01 / C-07 | P1 确认弹窗确认后不关闭，跨路由/叠加 | 主控在 18002 用 qaadmin 在**可见页面**重跑退出登录：点击退出 → 模态“退出登录？” → 点主按钮 → `POST /api/auth/logout` 200、token 清空、URL `/login`；**+200ms** `.ant-modal-confirm` 仍 1 个（关闭动画中），**+800ms 起 count=0**、wrap 全消失、`elementFromPoint` 命中登录输入框；+2s/+5s 仍 0。**未复现**。首版残留最可能是锁屏 hidden 暂停了 AntD 退场动画/定时器。 | **撤销**，C-07 记“未复现/待复核”（不计 PASS/FAIL）；`raw/lead/repro_modal_result.json` |
| F-03 / RT-16 | SSH 终端 WS 握手 400，重连 31 次 | 主控在 18001 建临时 SSH 连接后，Node v24 内置 WebSocket 直连 `/ws/terminal/{id}`：open 15ms、1800ms 仍打开、close 3869ms。frontend-e2e 裸 socket 直连带 `Connection: Upgrade` → **101 Switching Protocols**（`Sec-WebSocket-Accept` 校验通过），随后收到服务端 “ssh 握手或认证失败” fatal error 帧 + 1000 关闭（临时连接无密码，预期）。**只有**不带 `Connection: Upgrade` 的代理式对照才 400。 | **撤销**，RT-16 记“不成立（夹具伪影）”；`raw/lead/ws_direct_probe.txt`、`logs/ws-direct-verify.json` |
| F-08 / RT-23 | SQL LSP WebSocket 400 | 主控直连 `/ws/lsp/{id}?db=test` open 6ms；frontend-e2e 直连 **101**、accept 校验通过、1.5s 后连接仍打开。代理式对照 400。 | **撤销**，RT-23 记“不成立（夹具伪影）”；同上 |

- 根因：首版为了在锁屏环境里操作页面，使用了自写的同源 `qa_proxy.py`（`http.client` 正向转发，**不支持 WebSocket Upgrade**，会剥掉 `Connection`/`Upgrade`），因此 `/ws/...` 的 400 是**夹具伪影**，不是产品缺陷；F-01 的“弹窗永久残留”是 hidden 页面动画/定时器被暂停的**夹具伪影**。
- **仅证明 WS 握手成功，不宣称 SSH 终端 / LSP 全功能通过**：未验证终端交互输入输出、LSP 语义（补全/诊断）。
- **有效缺陷仍为 5 个**：F-02（P2）、F-04/F-05/F-06/F-07（P3）。首版 9 个 FAIL 中 3 个剔除 → **44 PASS / 6 FAIL / 3 不成立或待复测**。
- 首版原始记录（DOM 快照、HTTP 日志）仍保留，作为夹具限制的审计证据。
"""
rep(anchor, addition)

# ---------- 2.1 note on 400 ----------
rep("  - 400：`/ws/terminal/<ssh回环连接>` 31 次（重连循环）、`/ws/lsp/<sql连接>?db=` 3 次；\n",
    "  - 400：`/ws/terminal/<ssh回环连接>` 31 次（重连循环）、`/ws/lsp/<sql连接>?db=` 3 次 —— **12-25 复核：这两类 400 全部来自 qa_proxy 不支持 WebSocket Upgrade（夹具伪影），直连为 101，见 §1.1**；\n")

# ---------- 2.2 boundary ----------
rep("- 18002：创建并删除了临时普通用户 `qa_fe_ui_1824`；未改其它账号。\n",
    "- 18002：创建并删除了临时普通用户 `qa_fe_ui_1824`；未改其它账号。\n- 2026-12-25 复核：在 18001 临时创建并删除 SSH 测试连接 2 次（`qa_ws_direct_*`，最终 `GET /api/connections` = `[]`）；未写 18000/18002。\n")

# ---------- 3.1 rows ----------
old_rt16 = "| RT-16 | `/terminal/:id` | **FAIL** | 终端页渲染，但 `GET /ws/terminal/391234739236765696` **400**（31 次重连）；页面显示“等待终端连接… / 连接已断开，2s 后第 2/5 次重连 / 立即重连”。见 F-03 |\n"
new_rt16 = "| RT-16 | `/terminal/:id` | **不成立（夹具伪影）** | 终端页渲染正常。首版 `GET /ws/terminal/391234739236765696` 400×31 来自 qa_proxy（http.client 正代，剥 Connection/Upgrade）；12-25 直连 18001 复核为 101 握手成功（§1.1）。原 F-03 撤销 |\n"
rep(old_rt16, new_rt16)

old_rt23 = "| RT-23 | SQL LSP WebSocket | **FAIL** | `/ws/lsp/25b1…?db=` 400（3 次，空 db 参数）及 `?db=eval_management` 400（日志中）；SQL 控制台/设计器正常渲染，但控制台持续报错。见 F-08 |\n"
new_rt23 = "| RT-23 | SQL LSP WebSocket | **不成立（夹具伪影）** | SQL 控制台/设计器正常渲染。首版 `/ws/lsp/25b1…` 的 400 同样来自 qa_proxy；12-25 直连 18001 复核为 101 握手成功且连接保持（1.5s）。原 F-08 撤销 |\n"
rep(old_rt23, new_rt23)

rep("> 其它：SQL 看板与控制台首屏有真正的库/表数据；18000 无鉴权切换（`/api/auth/mode` → `authRequired:false`）。\n",
    "> 其它：SQL 看板与控制台首屏有真正的库/表数据；18000 无鉴权切换（`/api/auth/mode` → `authRequired:false`）。\n>\n> **12-25 直连 WS 复核**：主控 Node 直连 18001 的 `/ws/terminal/{id}` open 15ms（1800ms 仍打开，3869ms 关闭，1005）、`/ws/lsp/{id}?db=test` open 6ms；frontend-e2e 裸 socket 复核 101 且 accept 校验通过（`logs/ws-direct-verify.json`）。terminal 101 后收到无密码的 SSH 认证失败 fatal error 帧 + 1000 关闭（预期），仅证明握手成功。\n")

# ---------- 3.3 C-07 ----------
old_c07 = "| C-07 | 确认弹窗确认后关闭 | **FAIL** | 确认后 `.ant-modal-confirm` 仍在 DOM，`.ant-modal-wrap` display:block/visibility:visible，`document.elementFromPoint(720,300).className === \"ant-modal-wrap\"`，在 `/login`、重新登录后的 `/connections`/`/settings` 仍存在 20s+，再登出会叠成 2 个。见 F-01 |\n"
new_c07 = "| C-07 | 确认弹窗确认后关闭 | **未复现（复核撤销）** | 首版在锁屏 hidden 页面观察到 modal 残留。主控 12-25 在**可见页面**（Playwright Edge headless，1440×900）复测退出登录：确认后 +200ms 仍 1 个（退场动画中），**+800ms 起 count=0**、wrap 消失、elementFromPoint 命中登录输入框；+2s/+5s 仍 0。F-01 撤销（§1.1） |\n"
rep(old_c07, new_c07)

# ---------- section 4 restructure ----------
start = s.index("## 4. 缺陷清单")
end = s.index("## 5. 兼容矩阵")
sec = s[start:end]
parts = sec.split("\n### ")
head = parts[0]
blocks = {}
for part in parts[1:]:
    key = part[:4]
    blocks[key] = "### " + part
print("section 4 blocks:", list(blocks))

new_intro = """## 4. 缺陷清单

> 级别：P1 高（阻断验收/核心流程）、P2 中、P3 低。
> **2026-12-25 复核后有效缺陷 5 个：P2×1、P3×4**（F-02、F-04、F-05、F-06、F-07），对应 6 个 FAIL：C-11、RT-20、RT-22、B-07、E-02、E-03。
> 本报告中的 DOM 原文摘录见 `logs/dom-findings.md`；请求明细见 `logs/proxy/events.jsonl`。

"""

revoked = """### 4.3 已撤销的首版缺陷（复核后不成立，不计入统计）

> 以下 3 条为 2026-12-24 首版记录；12-25 经主控在可见页面 / 直连 WebSocket 复核，判定为**测试夹具伪影**，已从有效缺陷和 PASS/FAIL 统计中剔除。保留首版原文要点供审计。

#### F-01（首版 P1，已撤销）确认弹窗确认后不关闭 → 实为锁屏 hidden 页面伪影，未能复现
- 首版记录：在 18002 登录态（页面 hidden）确认退出登录/删除账号后，`.ant-modal-confirm` 仍留 DOM 且 `.ant-modal-wrap` display:block/visibility:visible，`elementFromPoint(720,300)` 命中遮罩；SPA 跨路由、重新登录后仍存在，可叠成 2 个。
- 复核：主控用 Python Playwright + Edge 157 headless（1440×900，`document.visibilityState` 可见）独立重跑退出登录：点击退出 → 模态 → 点主按钮 → `POST /api/auth/logout` 200、token 清空、URL `/login`；+200ms `.ant-modal-confirm`=1（关闭动画中），**+800ms 起 =0**、wrap 全消失、elementFromPoint 命中登录输入框；+2s/+5s 仍 0。**未能复现**。
- 判断：首版页面被锁屏置为 hidden，AntD 退场动画/定时器被暂停，造成“永久残留”的假象；**非产品缺陷**。证据：`docs/qa/acceptance-2026-12-24/raw/lead/repro_modal_result.json`（及同目录 before/after png、stdout.txt）。若在可见页面仍有复现，可携新证据重开。

#### F-03（首版 P2，已撤销）SSH 终端 WS 400 → 实为 qa_proxy 不支持 Upgrade
- 首版记录：`/terminal/391234739236765696` 页面显示“等待终端连接…/重连”，`GET /ws/terminal/...` 400 ×31。
- 复核：主控在 18001 建临时 SSH 连接，Node v24 内置 WebSocket 直连 `/ws/terminal/{id}`：open 15ms，1800ms 仍打开，close 3869ms。frontend-e2e 裸 socket 直连带 `Connection: Upgrade` 得 101，`Sec-WebSocket-Accept` 校验通过；随后收到“ssh: 127.0.0.1:22 协议握手或认证失败…unable to authenticate” fatal error 帧并 1000 关闭（临时连接无密码，属预期）。**只有**不带 `Connection: Upgrade` 的代理式对照才 400（复现）。
- 判断：400 来自自写同源反向代理 `qa_proxy.py`（`http.client` 正代剥掉 Connection/Upgrade，不支持 WebSocket 隧道），**测试夹具伪影，非产品缺陷**。仅证明握手成功，**不宣称 SSH 终端全功能通过**（未验证输入输出/交互）。证据：`raw/lead/ws_direct_probe.txt`、`frontend/logs/ws-direct-verify.json`。

#### F-08（首版 P3，已撤销）SQL LSP WS 400 → 实为 qa_proxy 不支持 Upgrade
- 首版记录：`/sql/:id`、`/sql/:id/design` 的 `/ws/lsp/...` 400（空 db 与 `?db=eval_management`）。
- 复核：主控直连 `/ws/lsp/{id}?db=test` open 6ms；frontend-e2e 直连 101、accept 校验通过、1.5s 后仍打开。代理式对照（无 Connection 头）400。
- 判断：同上，**测试夹具伪影，撤销**。证据同上。

"""

new_sec = (new_intro + blocks["F-02"] + "\n" + blocks["F-04"] + "\n" + blocks["F-05"] + "\n"
           + blocks["F-06"] + "\n" + blocks["F-07"] + "\n" + revoked + blocks["附：非缺"])

# blocks end with '\n' (already); ensure separation between blocks and revoked heading.
s = s[:start] + new_sec + s[end:]

# ---------- 5 compatibility: add WS row ----------
rep("| 网络 | 本机回环 + localhost 端口转发（HTTP）；无 HTTPS/反向代理/跨域 | ❌ 未测 |\n",
    "| 网络 | 本机回环 + localhost 端口转发（HTTP）；无 HTTPS/反向代理/跨域 | ❌ 未测 |\n| WebSocket | 直连 18001（frontend-e2e 裸 socket）与主控 Node 直连（18001） | ✅ `/ws/terminal/{id}`、`/ws/lsp/{id}?db=test` 握手 101（accept 校验通过）；仅握手，未验证终端交互/LSP 语义；经 qa_proxy 的 400 为夹具伪影 |\n")

# ---------- 7 leftovers ----------
rep("| 18001 | `QA-FE-临时连接`（MySQL，127.0.0.1:3306） | 已通过 UI 删除；`GET /api/connections` → `[]` ✅ |\n",
    "| 18001 | `QA-FE-临时连接`（MySQL，127.0.0.1:3306） | 已通过 UI 删除；`GET /api/connections` → `[]` ✅ |\n| 18001 | 复核用临时 SSH 连接 `qa_ws_direct_*`（2 次） | 已 DELETE；12-25 09:22 复核后 `GET /api/connections` → `[]`（测试前也为空）✅ |\n")

# ---------- 8 artifact index ----------
rep("| `logs/dom-findings.md` | F-01/F-02/F-03/F-07 等缺陷的 DOM 原文证据 |\n",
    "| `logs/dom-findings.md` | 首版 DOM 原文证据（F-01/F-03 现已撤销，见 §1.1） |\n| `logs/ws-direct-verify.json` | 12-25 直连 WS 复核：101 + accept 校验、SSH 认证失败帧（预期）、代理式 400 对照 |\n")
rep("| `scripts/qa/acceptance/frontend/qa_sink.py` | QA 结果落盘小服务 |\n",
    "| `scripts/qa/acceptance/frontend/qa_sink.py` | QA 结果落盘小服务 |\n| `scripts/qa/acceptance/frontend/ws_direct_verify.py` | 12-25 直连 WS 握手复核脚本（stdlib，建/删 18001 临时 SSH 连接） |\n")

# ---------- footer ----------
rep("*报告由 frontend-e2e 生成；时间 2026-12-24 18:33 (+08:00)。*\n",
    "*报告由 frontend-e2e 生成；首版 2026-12-24 18:33，复核订正 2026-12-25 09:30 (+08:00)。*\n")

assert s != orig
with open(REPORT, "w", encoding="utf-8") as f:
    f.write(s)
print("report updated,", len(orig), "->", len(s), "chars")
