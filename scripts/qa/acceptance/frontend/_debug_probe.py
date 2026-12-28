import os
import subprocess
import time
import urllib.request

HSHELL = r"C:\Users\42451\AppData\Local\ms-playwright\chromium_headless_shell-1234\chrome-headless-shell-win64\chrome-headless-shell.exe"
WS = r"E:\Workspace\omni-console"
LOGDIR = os.path.join(WS, "docs", "qa", "acceptance-2026-12-24", "frontend", "logs")

sets = {
    "base": ["--no-sandbox", "--disable-gpu", "--no-first-run"],
    "harness": ["--no-sandbox", "--disable-gpu", "--no-first-run", "--disable-background-networking",
                "--disable-component-update", "--disable-sync", "--disable-extensions", "--window-size=1440,900"],
}
for i, (name, flags) in enumerate(sets.items()):
    port = 9380 + i
    base = os.path.join(WS, ".qa-runtime", "fe-probe-" + name)
    os.makedirs(base, exist_ok=True)
    lf = open(os.path.join(LOGDIR, "probe-%s.log" % name), "wb")
    t0 = time.time()
    p = subprocess.Popen([HSHELL, "--remote-debugging-port=%d" % port, "--user-data-dir=" + base] + flags + ["about:blank"],
                         stdout=lf, stderr=lf, cwd=os.path.dirname(HSHELL))
    print("==", name)
    while time.time() - t0 < 16:
        t = time.time()
        try:
            r = urllib.request.urlopen("http://127.0.0.1:%d/json/version" % port, timeout=1.5)
            d = r.read()
            print("  t=%.1f GOT %d bytes in %.2fs (status %s)" % (t - t0, len(d), time.time() - t, r.status), flush=True)
        except Exception as e:
            print("  t=%.1f err %s (%.2fs)" % (t - t0, type(e).__name__, time.time() - t), flush=True)
        if p.poll() is not None:
            print("  died at %.1f" % (time.time() - t0))
            break
        time.sleep(1.0)
    print("   final rc", p.poll())
    if p.poll() is None:
        p.terminate()
        try:
            p.wait(timeout=4)
        except Exception:
            p.kill()
    lf.close()
