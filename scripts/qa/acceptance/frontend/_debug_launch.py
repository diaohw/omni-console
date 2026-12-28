import os
import subprocess
import time
import urllib.request

os.environ["PYTHONIOENCODING"] = "utf-8"
EDGE = r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe"
CHROME = os.path.expandvars(r"%LOCALAPPDATA%\ms-playwright\chromium-1234\chrome-win64\chrome.exe")
print("chrome exists", os.path.exists(CHROME))


def try_launch(exe, port, name):
    prof = os.path.join(r"E:\Workspace\omni-console\.qa-runtime", "fe-" + name)
    os.makedirs(prof, exist_ok=True)
    log = os.path.join(r"E:\Workspace\omni-console\docs\qa\acceptance-2026-12-24\frontend\logs", name + "-launch.log")
    with open(log, "wb") as f:
        p = subprocess.Popen(
            [exe, "--headless=new", f"--remote-debugging-port={port}", "--user-data-dir=" + prof,
             "--no-first-run", "--no-default-browser-check", "--disable-gpu", "--no-sandbox",
             "--enable-logging=stderr", "--v=0", "about:blank"],
            stdout=f, stderr=f,
        )
    up = False
    for i in range(60):
        time.sleep(0.5)
        rc = p.poll()
        if rc is not None:
            print(name, "exited early rc=", hex(rc & 0xffffffff), "after", i * 0.5, "s")
            break
        try:
            urllib.request.urlopen(f"http://127.0.0.1:{port}/json/version", timeout=1).read()
            print(name, "UP after", i * 0.5)
            up = True
            break
        except Exception:
            pass
    if up:
        time.sleep(1)
        print(name, "rc after 1s", p.poll(), "profile entries", len(os.listdir(prof)))
        p.terminate()
        try:
            p.wait(timeout=5)
        except Exception:
            p.kill()
    print("---- log tail ----")
    try:
        print(open(log, "rb").read().decode("utf-8", "replace")[-2000:])
    except Exception as e:
        print(e)


try_launch(CHROME, 9341, "pwchrome")
try_launch(EDGE, 9342, "edge")
