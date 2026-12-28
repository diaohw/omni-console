import os
import socket
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import win_pipe_shim
win_pipe_shim.install()
from playwright.sync_api import sync_playwright
import fe_harness as H

t0 = time.time()
s = H.Session("smoke3-conn", None)
# TCP-only readiness probe (no HTTP request to the DevTools endpoint)
t_probe = time.time()
ready = False
while time.time() - t_probe < 6:
    if s.proc.poll() is not None:
        break
    try:
        c = socket.create_connection(("127.0.0.1", s.port), timeout=0.3)
        c.close()
        ready = True
        break
    except Exception:
        time.sleep(0.1)
print("tcp ready", ready, "elapsed %.1fs" % s.elapsed(), flush=True)
time.sleep(0.2)
pw = sync_playwright().start()
print("pw started %.1fs" % (time.time() - t0), flush=True)
try:
    s.browser = pw.chromium.connect_over_cdp("http://127.0.0.1:%d" % s.port, timeout=8000)
    print("connected %.1fs" % s.elapsed(), flush=True)
    ctx = s.browser.contexts[0]
    print("contexts", len(s.browser.contexts), "pages", [(p.url, p.title()) for p in ctx.pages], flush=True)
    s.context = ctx
    s.page = ctx.pages[0] if ctx.pages else ctx.new_page()
    s.page.set_default_timeout(4000)
    s.page.set_default_navigation_timeout(8000)
    s._instrument(s.page)
    s.page.goto("http://127.0.0.1:18000/connections", wait_until="domcontentloaded", timeout=8000)
    print("goto done %.1fs" % s.elapsed(), flush=True)
    s.page.wait_for_selector("text=连接管理", timeout=5000)
    print("heading appeared %.1fs" % s.elapsed(), flush=True)
    s.settle(600)
    print("after settle %.1fs alive=%s" % (s.elapsed(), s.alive()), flush=True)
    txt = s.page.locator("body").inner_text()
    print("BODYLEN", len(txt))
    print("BODY", txt[:500].replace("\n", " | "))
    print("rolebutton", s.page.locator("[role=button]").count())
    print("shot", s.shot("_debug-smoke3"), "elapsed %.1fs" % s.elapsed(), flush=True)
    print("events", str(s.events())[:500], flush=True)
except Exception as e:
    print("EXC at %.1fs: %s" % (s.elapsed(), str(e)[:800]), flush=True)
s.close()
pw.stop()
print("TOTAL %.1fs" % (time.time() - t0), flush=True)
