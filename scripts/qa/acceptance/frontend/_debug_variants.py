"""Try browser launch variations to find one that survives the DSH sandbox."""
import os
import subprocess
import sys
import time
import urllib.request

EDGE = r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe"
CHROME = r"C:\Users\42451\AppData\Local\ms-playwright\chromium-1234\chrome-win64\chrome.exe"
HSHELL = r"C:\Users\42451\AppData\Local\ms-playwright\chromium_headless_shell-1234\chrome-headless-shell-win64\chrome-headless-shell.exe"
WS = r"E:\Workspace\omni-console"
LOGDIR = os.path.join(WS, r"docs\qa\acceptance-2026-12-24\frontend\logs")
TMP = os.environ.get("TEMP", r"C:\Users\42451\AppData\Local\Temp\dsh-JITaog")

VARIANTS = [
    ("edge-temp", EDGE, ["--headless=new", "--no-first-run", "--no-default-browser-check", "--disable-gpu", "--no-sandbox"], "temp"),
    ("edge-features", EDGE, ["--headless=new", "--no-first-run", "--no-default-browser-check", "--disable-gpu", "--no-sandbox", "--disable-features=NetworkServiceSandbox", "--in-process-gpu", "--disable-crash-reporter"], "ws"),
    ("edge-single", EDGE, ["--headless=new", "--no-first-run", "--no-default-browser-check", "--disable-gpu", "--no-sandbox", "--single-process"], "ws"),
    ("chromium-hs", HSHELL, ["--no-sandbox", "--disable-gpu"], "ws"),
    ("chromium", CHROME, ["--headless=new", "--no-first-run", "--disable-gpu", "--no-sandbox"], "ws"),
    ("edge-plain", EDGE, ["--headless=new", "--no-first-run", "--no-default-browser-check", "--disable-gpu", "--no-sandbox"], "ws"),
]


def probe(port):
    try:
        with urllib.request.urlopen("http://127.0.0.1:%d/json/version" % port, timeout=1) as r:
            return r.read().decode("utf-8", "replace")
    except Exception:
        return None


for i, (name, exe, flags, where) in enumerate(VARIANTS):
    port = 9350 + i
    base = os.path.join(TMP, "qa-fe-%s" % name) if where == "temp" else os.path.join(WS, ".qa-runtime", "fe-%s" % name)
    os.makedirs(base, exist_ok=True)
    logp = os.path.join(LOGDIR, "variants-%s.log" % name)
    lf = open(logp, "wb")
    args = [exe, "--remote-debugging-port=%d" % port, "--user-data-dir=" + base] + flags + ["about:blank"]
    p = subprocess.Popen(args, stdout=lf, stderr=lf, cwd=os.path.dirname(exe))
    up = None
    t0 = time.time()
    while time.time() - t0 < 12:
        time.sleep(0.4)
        if p.poll() is not None:
            break
        r = probe(port)
        if r is not None:
            up = r
            break
    print("%s: up=%s after %.1fs poll=%s" % (name, bool(up), time.time() - t0, p.poll()), flush=True)
    if up:
        print("   ", up[:160].replace("\n", " "), flush=True)
        time.sleep(3)
        print("    alive after 3s:", p.poll(), flush=True)
        try:
            p.terminate()
            p.wait(timeout=4)
        except Exception:
            p.kill()
    lf.close()
print("done")
