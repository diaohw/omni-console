import base64
import json
import os
import sys
import time
import urllib.request
import websocket

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import fe_harness as H

s = H.Session("pagews", None, extra_args=sys.argv[1:])
portfile = os.path.join(s.profile, "DevToolsActivePort")
lines = None
t0 = time.time()
while time.time() - t0 < 6:
    if s.proc.poll() is not None:
        break
    if os.path.exists(portfile):
        lines = open(portfile, "rb").read().decode().splitlines()
        if len(lines) >= 2:
            break
    time.sleep(0.05)
port = lines[0].strip()
print("port", port, "at %.1fs" % s.elapsed(), flush=True)
try:
    t = time.time()
    data = json.loads(urllib.request.urlopen("http://127.0.0.1:%s/json/list" % port, timeout=3).read())
    print("json/list got in %.2fs:" % (time.time() - t), [(d.get("type"), d.get("url"), d.get("webSocketDebuggerUrl", "")[:90]) for d in data], flush=True)
    page = [d for d in data if d.get("type") == "page"][0]
    ws = websocket.create_connection(page["webSocketDebuggerUrl"], timeout=4)
    print("page ws connected %.1fs" % s.elapsed(), flush=True)
    mid = [0]
    def send(method, params=None):
        mid[0] += 1
        ws.send(json.dumps({"id": mid[0], "method": method, "params": params or {}}))
        return mid[0]
    def recv_until(idn, timeout=4):
        end = time.time() + timeout
        ws.settimeout(timeout)
        while time.time() < end:
            try:
                m = json.loads(ws.recv())
            except Exception as e:
                print("recv err", repr(e)[:100]); return None
            if m.get("id") == idn:
                return m
            if "method" in m:
                print("   evt:", m["method"], flush=True)
        return None
    i = send("Runtime.evaluate", {"expression": "1+1"})
    print("eval:", str(recv_until(i))[:200], flush=True)
    i = send("Page.enable")
    recv_until(i)
    i = send("Runtime.enable")
    recv_until(i)
    print("enabled %.1fs" % s.elapsed(), flush=True)
    i = send("Page.navigate", {"url": "http://127.0.0.1:18000/connections"})
    print("navigate sent %.1fs" % s.elapsed(), flush=True)
    end = time.time() + 6
    ws.settimeout(1)
    while time.time() < end and s.alive():
        try:
            m = json.loads(ws.recv())
            if "method" in m and m["method"] in ("Page.loadEventFired", "Page.domContentEventFired", "Page.frameNavigated"):
                print("   EVT", m["method"], "at %.1fs" % s.elapsed(), flush=True)
            if m.get("id") == i:
                print("   navigate response", str(m)[:200], flush=True)
        except Exception:
            pass
    print("after wait %.1fs alive=%s" % (s.elapsed(), s.alive()), flush=True)
    i = send("Runtime.evaluate", {"expression": "document.title + ' :: ' + document.body.innerText.slice(0,300)"})
    print("after nav:", str(recv_until(i))[:500], flush=True)
    print("alive", s.alive(), "elapsed %.1fs" % s.elapsed(), flush=True)
    i = send("Page.captureScreenshot", {"format": "png"})
    recv_until(i)
    print("shot done %.1fs" % s.elapsed(), flush=True)
except Exception as e:
    import traceback; traceback.print_exc(limit=2)
finally:
    s.close()
print("done")
