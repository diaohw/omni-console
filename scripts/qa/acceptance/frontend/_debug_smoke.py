import os
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import win_pipe_shim
win_pipe_shim.install()
from playwright.sync_api import sync_playwright
import fe_harness as H

t0 = time.time()
pw = sync_playwright().start()
print("pw started %.1fs" % (time.time() - t0), flush=True)
s = H.Session("smoke-conn", pw)
ok = s.connect()
print("connect", ok, s.error, "elapsed %.1fs" % s.elapsed(), flush=True)
if ok:
    try:
        s.page.goto("http://127.0.0.1:18000/connections", wait_until="domcontentloaded", timeout=8000)
        print("goto done %.1fs" % s.elapsed(), flush=True)
        s.page.wait_for_selector("text=连接管理", timeout=5000)
        print("heading appeared %.1fs" % s.elapsed(), flush=True)
        s.settle(800)
        print("after settle %.1fs alive=%s" % (s.elapsed(), s.alive()), flush=True)
        txt = s.page.locator("body").inner_text()
        print("BODYLEN", len(txt), flush=True)
        print("BODY", txt[:400].replace("\n", " | "), flush=True)
        print("cards", s.page.locator("[role=button]").count(), flush=True)
        print("shot", s.shot("_debug-smoke"), "elapsed %.1fs" % s.elapsed(), flush=True)
    except Exception as e:
        print("EXC at %.1fs: %s" % (s.elapsed(), str(e).splitlines()[0]), flush=True)
    print("events", s.events(), flush=True)
s.close()
pw.stop()
print("TOTAL %.1fs" % (time.time() - t0), flush=True)
