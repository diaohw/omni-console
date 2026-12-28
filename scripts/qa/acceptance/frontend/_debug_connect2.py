import os
import subprocess
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import win_pipe_shim

win_pipe_shim.install()

EDGE = r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe"
ROOT = r"E:\Workspace\omni-console\.qa-runtime\fe-edge-connect2"
LOG = r"E:\Workspace\omni-console\docs\qa\acceptance-2026-12-24\frontend\logs\connect2-launch.log"
os.makedirs(ROOT, exist_ok=True)
with open(LOG, "wb") as f:
    p = subprocess.Popen(
        [EDGE, "--headless=new", "--remote-debugging-port=9344", "--user-data-dir=" + ROOT,
         "--no-first-run", "--no-default-browser-check", "--disable-gpu", "--no-sandbox",
         "--enable-logging=stderr", "--v=0", "about:blank"],
        stdout=f, stderr=f,
    )
print("pid", p.pid)
up = False
for i in range(60):
    time.sleep(0.5)
    rc = p.poll()
    if rc is not None:
        print("exited early", hex(rc & 0xffffffff), "at", i * 0.5)
        break
    r = subprocess.run(["curl.exe", "-s", "-m", "2", "http://127.0.0.1:9344/json/version"], capture_output=True, text=True)
    if r.returncode == 0 and r.stdout.strip():
        print("curl up after", i * 0.5, r.stdout[:80].replace("\n", " "))
        up = True
        break
print("up", up, "poll", p.poll())

if up:
    from playwright.sync_api import sync_playwright
    try:
        with sync_playwright() as pw:
            b = pw.chromium.connect_over_cdp("http://127.0.0.1:9344")
            print("connected", b.version, "contexts", len(b.contexts))
            ctx = b.contexts[0]
            pg = ctx.pages[0] if ctx.pages else ctx.new_page()
            pg.goto("http://127.0.0.1:18000/connections", wait_until="domcontentloaded")
            pg.wait_for_timeout(2000)
            print("TITLE", pg.title(), "URL", pg.url)
            print("cards", pg.locator("[role=button]").count())
            print("BODY", pg.locator("body").inner_text()[:150].replace("\n", " | "))
            print("still alive", p.poll())
            b.close()
    except Exception:
        import traceback
        traceback.print_exc(limit=4)
p.terminate()
try:
    p.wait(timeout=5)
except Exception:
    p.kill()
print("done")
