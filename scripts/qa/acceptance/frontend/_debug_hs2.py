"""Find exactly when the headless-shell dies: idle vs CDP attach vs navigation."""
import json
import os
import subprocess
import sys
import time
import urllib.request

HSHELL = r"C:\Users\42451\AppData\Local\ms-playwright\chromium_headless_shell-1234\chrome-headless-shell-win64\chrome-headless-shell.exe"
WS = r"E:\Workspace\omni-console"
BASE = os.path.join(WS, ".qa-runtime", "fe-hs2")
LOG = os.path.join(WS, r"docs\qa\acceptance-2026-12-24\frontend\logs\hs2-launch.log")
PORT = 9361
extra = sys.argv[1:] if len(sys.argv) > 1 else []
os.makedirs(BASE, exist_ok=True)
lf = open(LOG, "wb")
p = subprocess.Popen([HSHELL, "--remote-debugging-port=%d" % PORT, "--user-data-dir=" + BASE,
                      "--no-sandbox", "--disable-gpu", "--no-first-run", "--enable-logging=stderr", "--v=0",
                      "about:blank"] + extra, stdout=lf, stderr=lf, cwd=os.path.dirname(HSHELL))
state = {"t0": time.time()}


def alive(tag):
    rc = p.poll()
    print("[%.1fs] %s alive=%s rc=%s" % (time.time() - state["t0"], tag, rc is None, rc), flush=True)
    return rc is None


def get(path):
    with urllib.request.urlopen("http://127.0.0.1:%d%s" % (PORT, path), timeout=2) as r:
        return json.loads(r.read().decode())


for i in range(60):
    time.sleep(0.25)
    if p.poll() is not None:
        print("died at startup")
        sys.exit(1)
    try:
        get("/json/version")
        print("up after %.2fs" % (time.time() - state["t0"]))
        break
    except Exception:
        pass

for k in range(4):
    time.sleep(5)
    if not alive("idle+%ds" % ((k + 1) * 5)):
        sys.exit(0)

try:
    pages = get("/json/list")
    print("pages", [(x["type"], x["url"]) for x in pages])
    wsurl = [x for x in pages if x["type"] == "page"][0]["webSocketDebuggerUrl"]
    import websocket
    ws = websocket.create_connection(wsurl, timeout=10)
    print("ws connected")
    mid = 0
    def send(method, params=None):
        global mid
        mid += 1
        ws.send(json.dumps({"id": mid, "method": method, "params": params or {}}))
        return mid
    send("Page.enable")
    send("Runtime.enable")
    send("Page.navigate", {"url": "http://127.0.0.1:18000/connections"})
    end = time.time() + 10
    while time.time() < end:
        try:
            r = ws.recv()
            if isinstance(r, str):
                m = json.loads(r)
                if m.get("method") in ("Page.loadEventFired", "Runtime.executionContextCreated", "Page.frameNavigated"):
                    print("EVENT", m.get("method"), str(m)[:150])
        except Exception as e:
            print("recv err", e)
            break
        if not alive("after navigate"):
            break
    print("alive after navigate:", p.poll() is None)
    if p.poll() is None:
        send("Page.captureScreenshot", {"format": "png"})
        try:
            ws.settimeout(5)
            while True:
                m = json.loads(ws.recv())
                if m.get("id") == mid:
                    import base64
                    data = base64.b64decode(m["result"]["data"])
                    out = os.path.join(WS, r"docs\qa\acceptance-2026-12-24\frontend\screenshots\_debug-hs2.png")
                    open(out, "wb").write(data)
                    print("shot bytes", len(data))
                    break
        except Exception as e:
            print("shot err", e)
finally:
    if p.poll() is None:
        p.terminate()
        try:
            p.wait(timeout=4)
        except Exception:
            p.kill()
    lf.close()
print("done")
