#!/usr/bin/env python3
"""Probe: launch chrome-headless-shell directly at a URL (single-process) and
try to read the DOM via the one-shot /json/list + page websocket."""
import json
import os
import subprocess
import sys
import time
import urllib.request

ROOT = os.path.dirname(os.path.abspath(__file__))
HSHELL = os.path.join(
    os.environ.get("LOCALAPPDATA", r"C:\Users\42451\AppData\Local"),
    "ms-playwright", "chromium_headless_shell-1234", "chrome-headless-shell-win64",
    "chrome-headless-shell.exe",
)
TMP = os.path.join(ROOT, ".qa-runtime")


def main(url):
    prof = os.path.join(TMP, f"direct-{int(time.time()*1000)}")
    os.makedirs(prof, exist_ok=True)
    args = [HSHELL, "--headless", "--remote-debugging-port=0", f"--user-data-dir={prof}",
            "--no-sandbox", "--disable-gpu", "--no-first-run", "--remote-allow-origins=*",
            "--single-process", url]
    log = open(os.path.join(ROOT, "logs", "direct.log"), "wb")
    t0 = time.time()
    p = subprocess.Popen(args, stdout=log, stderr=subprocess.STDOUT)
    print("popen", p.pid, flush=True)
    portf = os.path.join(prof, "DevToolsActivePort")
    ws = None
    try:
        while time.time() - t0 < 8:
            if os.path.exists(portf):
                data = open(portf).read().split()
                if len(data) >= 2:
                    port = data[0]
                    break
            if p.poll() is not None:
                print("exited early", p.poll())
                return
            time.sleep(0.1)
        else:
            print("no port file")
            return
        print("port", port, "at", round(time.time() - t0, 2), flush=True)
        # ONE HTTP request only
        try:
            raw = urllib.request.urlopen(f"http://127.0.0.1:{port}/json/list", timeout=3).read()
            targets = json.loads(raw)
            print("targets", [(t.get("type"), t.get("url")[:80]) for t in targets], flush=True)
            page = [t for t in targets if t.get("type") == "page"][0]
            ws = page.get("webSocketDebuggerUrl")
            print("ws", ws[:100], flush=True)
        except Exception as e:  # noqa: BLE001
            print("http fail", repr(e), flush=True)
            return
        import websocket
        conn = websocket.create_connection(ws, timeout=5, suppress_origin=True)
        i = 0
        def call(method, params=None):
            nonlocal i
            i += 1
            conn.send(json.dumps({"id": i, "method": method, "params": params or {}}))
            deadline = time.time() + 4
            while time.time() < deadline:
                msg = json.loads(conn.recv())
                if msg.get("id") == i:
                    return msg
            raise TimeoutError(method)
        print("evaluate...", round(time.time()-t0, 2), flush=True)
        r = call("Runtime.evaluate", {"expression": "JSON.stringify({rs:document.readyState,t:document.title,u:location.href,h:document.getElementById('root')?.innerHTML?.length||0,b:document.body.innerText.slice(0,500)})", "returnByValue": True})
        print(json.dumps(r)[:1500], flush=True)
        print("eval at", round(time.time()-t0, 2), flush=True)
        try:
            r2 = call("Page.captureScreenshot", {"format": "png"})
            if "result" in r2 and r2["result"].get("data"):
                import base64
                fn = os.path.join(ROOT, "..", "..", "..", "docs", "qa", "acceptance-2026-12-24", "frontend", "screenshots", "_debug-direct-url.png")
                with open(fn, "wb") as f:
                    f.write(base64.b64decode(r2["result"]["data"]))
                print("screenshot saved", round(time.time()-t0, 2), flush=True)
            else:
                print("no screenshot", json.dumps(r2)[:300], flush=True)
        except Exception as e:  # noqa: BLE001
            print("shot fail", repr(e), flush=True)
    finally:
        try:
            if p.poll() is None:
                p.terminate()
        except Exception:  # noqa: BLE001
            pass
        print("elapsed", round(time.time()-t0, 2), flush=True)


if __name__ == "__main__":
    main(sys.argv[1] if len(sys.argv) > 1 else "http://127.0.0.1:18000/connections")
