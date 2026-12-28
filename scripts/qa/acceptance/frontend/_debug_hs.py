import os
import subprocess
import sys
import time
import urllib.request

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import win_pipe_shim

win_pipe_shim.install()

HSHELL = r"C:\Users\42451\AppData\Local\ms-playwright\chromium_headless_shell-1234\chrome-headless-shell-win64\chrome-headless-shell.exe"
WS = r"E:\Workspace\omni-console"
BASE = os.path.join(WS, ".qa-runtime", "fe-hs")
LOG = os.path.join(WS, r"docs\qa\acceptance-2026-12-24\frontend\logs\hs-launch.log")
PORT = 9360
os.makedirs(BASE, exist_ok=True)
lf = open(LOG, "wb")
p = subprocess.Popen([
    HSHELL, "--remote-debugging-port=%d" % PORT, "--user-data-dir=" + BASE,
    "--no-sandbox", "--disable-gpu", "--no-first-run", "about:blank",
], stdout=lf, stderr=lf, cwd=os.path.dirname(HSHELL))

up = False
for i in range(80):
    time.sleep(0.25)
    if p.poll() is not None:
        print("exited", hex(p.poll() & 0xFFFFFFFF), i * 0.25)
        break
    try:
        r = urllib.request.urlopen("http://127.0.0.1:%d/json/version" % PORT, timeout=1).read()
        print("up after", i * 0.25, r[:100])
        up = True
        break
    except Exception:
        pass

if up:
    from playwright.sync_api import sync_playwright
    with sync_playwright() as pw:
        browser = pw.chromium.connect_over_cdp("http://127.0.0.1:%d" % PORT)
        print("version", browser.version, "contexts", len(browser.contexts))
        ctx = browser.contexts[0]
        page = ctx.pages[0] if ctx.pages else ctx.new_page()
        page.on("console", lambda m: print("CONSOLE", m.type, m.text[:200]))
        page.on("pageerror", lambda e: print("PAGEERROR", str(e)[:200]))
        page.goto("http://127.0.0.1:18000/connections", wait_until="domcontentloaded", timeout=30000)
        page.wait_for_timeout(2500)
        print("TITLE", page.title(), "URL", page.url)
        print("BODYLEN", len(page.locator("body").inner_text()))
        print("BODY", page.locator("body").inner_text()[:400].replace("\n", " | "))
        print("screenshot dir exists", os.path.isdir(os.path.join(WS, "docs", "qa", "acceptance-2026-12-24", "frontend", "screenshots")))
        ss = os.path.join(WS, "docs", "qa", "acceptance-2026-12-24", "frontend", "screenshots", "_debug-hs.png")
        page.screenshot(path=ss, full_page=False)
        print("shot", os.path.getsize(ss))
        browser.close()

p.terminate()
try:
    p.wait(timeout=5)
except Exception:
    p.kill()
lf.close()
print("done")
