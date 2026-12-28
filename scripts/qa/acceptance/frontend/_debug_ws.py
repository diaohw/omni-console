import base64
import json
import os
import sys
import time
import websocket

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import fe_harness as H

s = H.Session("rawws", None)
portfile = os.path.join(s.profile, "DevToolsActivePort")
wsurl = None
t0 = time.time()
while time.time() - t0 < 6:
    if s.proc.poll() is not None:
        break
    if os.path.exists(portfile):
        lines = open(portfile, "rb").read().decode().splitlines()
        if len(lines) >= 2:
            wsurl = "ws://127.0.0.1:%s%s" % (lines[0].strip(), lines[1].strip())
            break
    time.sleep(0.05)
print("wsurl", wsurl, "at %.1fs" % s.elapsed(), flush=True)
try:
    t = time.time()
    ws = websocket.create_connection(wsurl, timeout=5)
    print("raw ws connected in %.2fs" % (time.time() - t), flush=True)
    mid = [0]
    def send(method, params=None, session=None):
        mid[0] += 1
        m = {"id": mid[0], "method": method, "params": params or {}}
        if session:
            m["sessionId"] = session
        ws.send(json.dumps(m))
        return mid[0]
    def recv_until(idn, timeout=5):
        end = time.time() + timeout
        ws.settimeout(timeout)
        while time.time() < end:
            try:
                m = json.loads(ws.recv())
            except Exception as e:
                print("recv err", e); return None
            if m.get("id") == idn:
                return m
            # print other events briefly
        return None
    i = send("Browser.getVersion")
    r = recv_until(i)
    print("Browser.getVersion:", str(r)[:200], flush=True)
    i = send("Target.getTargets")
    r = recv_until(i)
    tgts = (r or {}).get("result", {}).get("targetInfos", [])
    print("targets", [(t["type"], t["targetId"][:12], t["url"][:60]) for t in tgts], flush=True)
    page = [t for t in tgts if t["type"] == "page"][0]
    i = send("Target.attachToTarget", {"targetId": page["targetId"], "flatten": True})
    r = recv_until(i)
    sid = r["result"]["sessionId"]
    print("attached session", sid[:16], flush=True)
    i = send("Runtime.evaluate", {"expression": "1+1"}, sid)
    print("eval:", str(recv_until(i))[:200], flush=True)
    i = send("Page.navigate", {"url": "http://127.0.0.1:18000/connections"}, sid)
    print("navigate sent at %.1fs" % s.elapsed(), flush=True)
    time.sleep(2.0)
    i = send("Runtime.evaluate", {"expression": "document.title + ' :: ' + document.body.innerText.slice(0,200)"}, sid)
    print("after nav:", str(recv_until(i))[:400], flush=True)
    print("alive", s.alive(), "elapsed %.1fs" % s.elapsed(), flush=True)
    i = send("Page.captureScreenshot", {"format": "png"}, sid)
    end = time.time() + 5
    while time.time() < end:
        ws.settimeout(2)
        try:
            m = json.loads(ws.recv())
        except Exception as e:
            print(e); break
        if m.get("id") == i:
            data = base64.b64decode(m["result"]["data"])
            out = os.path.join(H.SHOT_DIR, "_debug-rawws.png")
            open(out, "wb").write(data)
            print("shot", len(data), "elapsed %.1fs" % s.elapsed(), flush=True)
            break
except Exception as e:
    import traceback; traceback.print_exc(limit=3)
    print("EXC", str(e)[:300], flush=True)
finally:
    s.close()
print("done")
