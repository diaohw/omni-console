"""Measure headless-shell survival time under feature-flag variations."""
import os
import subprocess
import time
import urllib.request

HSHELL = r"C:\Users\42451\AppData\Local\ms-playwright\chromium_headless_shell-1234\chrome-headless-shell-win64\chrome-headless-shell.exe"
WS = r"E:\Workspace\omni-console"
LOGDIR = os.path.join(WS, "docs", "qa", "acceptance-2026-12-24", "frontend", "logs")

VARIANTS = [
    ("nsb", ["--disable-features=NetworkServiceSandbox"]),
    ("nsb-bg", ["--disable-features=NetworkServiceSandbox", "--disable-background-networking", "--disable-component-update", "--disable-sync"]),
    ("single", ["--single-process"]),
    ("nsb-ipgpu", ["--disable-features=NetworkServiceSandbox", "--in-process-gpu", "--disable-software-rasterizer"]),
]

for i, (name, extra) in enumerate(VARIANTS):
    port = 9370 + i
    base = os.path.join(WS, ".qa-runtime", "fe-flag-" + name)
    os.makedirs(base, exist_ok=True)
    lf = open(os.path.join(LOGDIR, "flags-%s.log" % name), "wb")
    t0 = time.time()
    p = subprocess.Popen([HSHELL, "--remote-debugging-port=%d" % port, "--user-data-dir=" + base,
                          "--no-sandbox", "--disable-gpu", "--no-first-run"] + extra + ["about:blank"],
                         stdout=lf, stderr=lf, cwd=os.path.dirname(HSHELL))
    up = None
    while time.time() - t0 < 30:
        time.sleep(0.3)
        if p.poll() is not None:
            break
        try:
            urllib.request.urlopen("http://127.0.0.1:%d/json/version" % port, timeout=1).read()
            if up is None:
                up = time.time() - t0
        except Exception:
            pass
    life = time.time() - t0
    print("%s: up=%s life=%.1fs rc=%s" % (name, up, life, p.poll()), flush=True)
    if p.poll() is None:
        p.terminate()
        try:
            p.wait(timeout=4)
        except Exception:
            p.kill()
    lf.close()
print("done")
