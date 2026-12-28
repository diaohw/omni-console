import json
import os
import sys
import time
import urllib.request
import websocket

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import fe_harness as H

s = H.Session("pagews3", None, extra_args=["--single-process"])
portfile = os.path.join(s.profile, "DevToolsActivePort")
t0 = time.time()
while time.time() - t0 < 6 and not (os.path.exists(portfile) and len(open(portfile).read().splitlines()) >= 2):
    time.sleep(0.05)
data = json.loads(urllib.request.urlopen("http://127.0.0.1:%s/json/list" % open(portfile).read().splitlines()[0], timeout=3).read())
page = [d for d in data if d.get("type") == "page"][0]
ws = websocket.create_connection(page["webSocketDebuggerUrl"], timeout=4)
mid = [0]
pending = {}


def send(method, params=None):
    mid[0] += 1
    ws.send(json.dumps({"id": mid[0], "method": method, "params": params or {}}))
    return mid[0]


def pump(until_id=None, timeout=4):
    end = time.time() + timeout
    while time.time() < end:
        ws.settimeout(max(0.05, end - time.time()))
        try:
            m = json.loads(ws.recv())
        except Exception as e:
            print("   recv err", repr(e)[:80], flush=True)
            return None
        if m.get("id") == until_id:
            return m
        if "method" in m:
            print("   evt", m["method"], flush=True)
    return None


print("eval", pump(send("Runtime.evaluate", {"expression": "1+1"}), 3), "at %.1f" % s.elapsed(), flush=True)

print("--- navigate data url at %.1f" % s.elapsed(), flush=True)
nid = send("Page.navigate", {"url": "data:text/html,<h1>Hello QA</h1><script>document.title='DATAOK'</script>"})
print("nav resp:", pump(nid, 3), flush=True)
r = pump(None, 1.5)
print("eval after data:", pump(send("Runtime.evaluate", {"expression": "location.href + ' | ' + document.readyState + ' | ' + (document.body ? document.body.innerText.slice(0,100) : '')"}), 3), "at %.1f" % s.elapsed(), flush=True)

print("--- navigate api url at %.1f" % s.elapsed(), flush=True)
nid = send("Page.navigate", {"url": "http://127.0.0.1:18000/api/auth/mode"})
print("nav resp:", pump(nid, 3), flush=True)
r = pump(None, 2.0)
print("eval after api:", pump(send("Runtime.evaluate", {"expression": "location.href + ' | ' + document.readyState + ' | ' + (document.body ? document.body.innerText.slice(0,200) : '')"}), 3), "at %.1f" % s.elapsed(), flush=True)
print("alive", s.alive())
s.close()
print("done")
