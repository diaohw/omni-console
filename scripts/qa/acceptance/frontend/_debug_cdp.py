import os
import subprocess
import sys
import time
import urllib.request

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import win_pipe_shim

win_pipe_shim.install()
node = r"D:\Environment\Python\Python314\Lib\site-packages\playwright\driver\node.exe"
js = 'fetch("http://127.0.0.1:18000/api/connections").then(r=>r.text()).then(t=>console.log(t.length)).catch(e=>{console.log("ERR",e.message);process.exit(1)})'
r = subprocess.run([node, "-e", js], capture_output=True, text=True, timeout=20)
print("node fetch api:", r.returncode, r.stdout[:100], r.stderr[:200])

EDGE = r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe"
prof = r"E:\Workspace\omni-console\.qa-runtime\fe-edge-profile3"
os.makedirs(prof, exist_ok=True)
p = subprocess.Popen(
    [EDGE, "--headless=new", "--remote-debugging-port=9335", "--user-data-dir=" + prof,
     "--no-first-run", "--no-default-browser-check", "--disable-gpu", "--no-sandbox", "about:blank"],
    stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
)
for i in range(40):
    try:
        urllib.request.urlopen("http://127.0.0.1:9335/json/version", timeout=1)
        print("up", i)
        break
    except Exception:
        time.sleep(0.25)
time.sleep(2)
print("poll", p.poll())
try:
    print("still", urllib.request.urlopen("http://127.0.0.1:9335/json/version", timeout=2).status)
except Exception as e:
    print("gone", e)
js2 = 'fetch("http://127.0.0.1:9335/json/version").then(r=>r.text()).then(t=>console.log(t.length)).catch(e=>{console.log("ERR",e.message);process.exit(1)})'
r = subprocess.run([node, "-e", js2], capture_output=True, text=True, timeout=20)
print("node fetch cdp:", r.returncode, r.stdout[:100], r.stderr[:200])

from playwright.sync_api import sync_playwright
try:
    with sync_playwright() as pw:
        b = pw.chromium.connect_over_cdp("http://127.0.0.1:9335")
        print("connected", b.version)
        ctx = b.contexts[0]
        pg = ctx.pages[0] if ctx.pages else ctx.new_page()
        pg.goto("http://127.0.0.1:18000/connections", wait_until="domcontentloaded")
        pg.wait_for_timeout(2000)
        print("TITLE", pg.title(), "URL", pg.url)
        b.close()
except Exception as e:
    import traceback
    traceback.print_exc(limit=5)
p.terminate()
