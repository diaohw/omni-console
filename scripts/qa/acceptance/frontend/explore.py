"""Ad-hoc exploration helper for the frontend acceptance run (kept as evidence of how
selectors were discovered; not part of the formal checks)."""
import json
import sys
import time
from playwright.sync_api import sync_playwright

EDGE = r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe"
BASE = "http://127.0.0.1:18000"

CONNS = {
    "mysql": "25b1a3371df6b96c40b29afffdd89c4b",
    "postgresql": "bc4515bed4bf6c3993a1b987ba39f403",
    "redis": "2b038258fdfc956be0068eed4b00906a",
    "dm": "1796802307573",
    "mongodb": "389226006021406720",
    "elasticsearch": "389226006189178880",
    "ssh": "391234739236765696",
    "kafka": "1796976658047",
    "rabbitmq": "1797477018343",
    "rocketmq": "391811084618563584",
    "mqtt": "391825577864069120",
    "clickhouse": "393343229795237888",
    "influxdb": "394401873622204416",
    "zookeeper": "394401873756422144",
}


def main():
    routes = [
        "/connections", "/connections/new",
        f"/connections/{CONNS['mysql']}/edit",
        f"/sql/{CONNS['mysql']}", f"/sql/{CONNS['mysql']}/design", f"/sql/{CONNS['mysql']}/er",
        f"/redis/{CONNS['redis']}", f"/mongo/{CONNS['mongodb']}", f"/es/{CONNS['elasticsearch']}",
        f"/influxdb/{CONNS['influxdb']}", f"/kafka/{CONNS['kafka']}", f"/rabbitmq/{CONNS['rabbitmq']}",
        f"/rocketmq/{CONNS['rocketmq']}", f"/mqtt/{CONNS['mqtt']}", f"/zk/{CONNS['zookeeper']}",
        f"/terminal/{CONNS['ssh']}", "/settings", "/login", "/no-such-route",
    ]
    with sync_playwright() as p:
        browser = p.chromium.launch(executable_path=EDGE, headless=True, args=["--no-sandbox"])
        print("browser", browser.browser_type.name, browser.version)
        ctx = browser.new_context(viewport={"width": 1440, "height": 900})
        page = ctx.new_page()
        errs = []
        page.on("console", lambda m: errs.append(("console", m.type, m.text[:300])) if m.type == "error" else None)
        page.on("pageerror", lambda e: errs.append(("pageerror", str(e)[:300])))
        page.on("response", lambda r: errs.append(("http", r.status, r.url[:200])) if r.status >= 400 else None)
        for r in routes:
            errs.clear()
            try:
                page.goto(BASE + r, wait_until="domcontentloaded", timeout=20000)
                page.wait_for_timeout(2500)
                txt = page.locator("body").inner_text()
                print("\n===", r, "url=", page.url, "chars=", len(txt))
                print("TEXT:", " | ".join(txt.splitlines()[:35])[:1200])
                btn = page.locator("button, [role=button], [role=tab]").all_inner_texts()
                print("BTN:", [b.strip().replace("\n", " ")[:30] for b in btn if b.strip()][:40])
                ph = page.locator("input, textarea").evaluate_all(
                    "els => els.slice(0,20).map(e => (e.placeholder||'') + '|' + (e.getAttribute('aria-label')||'') + '|' + (e.getAttribute('role')||''))"
                )
                print("INPUTS:", ph)
                print("ERR:", errs[:15])
            except Exception as e:
                print("EXC", r, repr(e)[:300])
        browser.close()


if __name__ == "__main__":
    main()
