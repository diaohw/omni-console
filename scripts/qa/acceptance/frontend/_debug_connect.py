import os
import subprocess
import sys
import time
import urllib.request

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import win_pipe_shim

win_pipe_shim.install()

EDGE = r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe"
ROOT = r"E:\Workspace\omni-console\.qa-runtime\fe-edge-connect"
os.makedirs(ROOT, exist_ok=True)
log = open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "..", "..", "docs", "qa", "acceptance-2026-12-24", "frontend", "logs", "connect-launch.log"), "wb")
p = subprocess.Popen(
    [EDGE, "--headless=new", "--remote-debugging-port=9343", "--user-data-dir=" + ROOT,
     "--no-first-run", "--no-default-browser-check", "--disable-gpu", "--no-sandbox", "about:blank"],
    stdout=log, stderr=log,
)
for i in range(60):
    time.sleep(0.5)
    try:
        urllib.request.urlopen("http://127.0.0.1:9343/json/version", timeout=1).read()
        print("edge up", i * 0.5)
        break
    except Exception:
        if p.poll() is not None:
            print("exited", hex(p.poll() & 0xffffffff))
            break

from playwright.sync_api import sync_playwright
try:
    with sync_playwright() as pw:
        b = pw.chromium.connect_over_cdp("http://127.0.0.1:9343")
        print("connected", b.version, "contexts", len(b.contexts))
        ctx = b.contexts[0]
        pg = ctx.pages[0] if ctx.pages else ctx.new_page()
        pg.goto("http://127.0.0.1:18000/connections", wait_until="domcontentloaded")
        pg.wait_for_timeout(2000)
        print("TITLE", pg.title(), "URL", pg.url)
        print("cards", pg.locator("[role=button]").count())
        print("BODY", pg.locator("body").inner_text()[:150].replace("\n", " | "))
        b.close()
except Exception as e:
    import traceback

    traceback.print_exc(limit=4)
p.terminate()
try:
    p.wait(timeout=5)
except Exception:
    p.kill()
print("done")
