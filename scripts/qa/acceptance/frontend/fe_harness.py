"""Frontend E2E harness for the DSH-sandboxed Windows environment.

The sandbox allows launching ``chrome-headless-shell`` only: bundled Chrome and Edge
die within ~12 s (mojo platform_channel CHECK) and Playwright's bundled browser
launch is EPERM.  We therefore start the headless shell ourselves (it survives
~11.5 s), connect with Playwright over CDP, and run each scenario as a SHORT
session with a fresh profile.  Everything is recorded; a target that dies before
a step completes is reported as an environment-limited (unstable) run, not as a
product failure.
"""
import json
import os
import socket
import subprocess
import sys
import time
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
WS = os.path.abspath(os.path.join(HERE, "..", "..", "..", ".."))
HSHELL = os.environ.get(
    "FE_HSHELL",
    r"C:\Users\42451\AppData\Local\ms-playwright\chromium_headless_shell-1234\chrome-headless-shell-win64\chrome-headless-shell.exe",
)
RUN_ROOT = os.path.join(WS, ".qa-runtime", "fe-run")
OUT_ROOT = os.path.join(WS, "docs", "qa", "acceptance-2026-12-24", "frontend")
SHOT_DIR = os.path.join(OUT_ROOT, "screenshots")
LOG_DIR = os.path.join(OUT_ROOT, "logs")
os.makedirs(RUN_ROOT, exist_ok=True)
os.makedirs(SHOT_DIR, exist_ok=True)
os.makedirs(LOG_DIR, exist_ok=True)


def free_port():
    s = socket.socket()
    s.bind(("127.0.0.1", 0))
    p = s.getsockname()[1]
    s.close()
    return p


class Session:
    """One short-lived headless-shell browser session with fresh profile."""

    def __init__(self, name, pw, viewport=(1440, 900), init_scripts=None, extra_args=None):
        self.name = name
        self.pw = pw
        self.viewport = viewport
        self.init_scripts = init_scripts or []
        self.console = []
        self.pageerrors = []
        self.failed = []
        self.bad_responses = []
        self.started = time.time()
        self.dead = False
        self.port = free_port()
        self.profile = os.path.join(RUN_ROOT, "%s-%d" % (name, int(time.time() * 1000) % 1000000))
        os.makedirs(self.profile, exist_ok=True)
        self.logpath = os.path.join(LOG_DIR, "hs-%s.log" % name)
        self.logf = open(self.logpath, "wb")
        args = [
            HSHELL,
            "--remote-debugging-port=%d" % self.port,
            "--user-data-dir=" + self.profile,
            "--no-sandbox",
            "--disable-gpu",
            "--no-first-run",
            "--remote-allow-origins=*",
        ] + (extra_args or []) + ["about:blank"]
        self.proc = subprocess.Popen(
            args, stdout=self.logf, stderr=self.logf, cwd=os.path.dirname(HSHELL)
        )
        self.browser = None
        self.page = None
        self.context = None
        self.error = None

    # -- lifecycle -------------------------------------------------------
    def wait_up(self, timeout=6.0):
        t0 = time.time()
        while time.time() - t0 < timeout:
            if self.proc.poll() is not None:
                self.dead = True
                self.error = "browser exited at startup rc=%s" % hex(self.proc.poll() & 0xFFFFFFFF)
                return False
            try:
                urllib.request.urlopen(
                    "http://127.0.0.1:%d/json/version" % self.port, timeout=1
                ).read()
                return True
            except Exception:
                time.sleep(0.1)
        self.error = "browser did not expose devtools within %.1fs" % timeout
        return False

    def connect(self):
        if not self.wait_up():
            return False
        try:
            self.browser = self.pw.chromium.connect_over_cdp(
                "http://127.0.0.1:%d" % self.port, timeout=5000
            )
            ctx = self.browser.contexts[0] if self.browser.contexts else None
            if ctx is None:
                self.error = "CDP connected but no browser context"
                return False
            self.context = ctx
            for script in self.init_scripts:
                ctx.add_init_script(script)
            pages = ctx.pages
            self.page = pages[0] if pages else ctx.new_page()
            self.page.set_default_timeout(4000)
            self.page.set_default_navigation_timeout(8000)
            try:
                self.page.set_viewport_size({"width": self.viewport[0], "height": self.viewport[1]})
            except Exception:
                pass
            self._instrument(self.page)
            return True
        except Exception as e:  # browser may die during connect
            self.error = "connect failed: %s" % (str(e).splitlines()[0] if str(e) else repr(e))
            return False

    def _instrument(self, page):
        page.on("console", lambda m: self.console.append({"type": m.type, "text": m.text[:500]}))
        page.on("pageerror", lambda e: self.pageerrors.append(str(e)[:500]))
        page.on("requestfailed", lambda r: self.failed.append({"url": r.url[:300], "method": r.method, "failure": (r.failure or "")[:200]}))
        page.on("response", lambda r: self.bad_responses.append({"status": r.status, "url": r.url[:300]}) if r.status >= 400 else None)

    def new_page(self):
        """New page in the same context (for dialogs/popups)."""
        pg = self.context.new_page()
        try:
            pg.set_default_timeout(4000)
            pg.set_viewport_size({"width": self.viewport[0], "height": self.viewport[1]})
        except Exception:
            pass
        self._instrument(pg)
        return pg

    def alive(self):
        return self.proc.poll() is None

    def elapsed(self):
        return time.time() - self.started

    def close(self):
        try:
            if self.browser is not None:
                self.browser.close()
        except Exception:
            pass
        try:
            if self.proc.poll() is None:
                self.proc.terminate()
            try:
                self.proc.wait(timeout=3)
            except Exception:
                self.proc.kill()
        except Exception:
            pass
        try:
            self.logf.close()
        except Exception:
            pass

    def shot(self, tag, full_page=False):
        """Screenshot to screenshots/<tag>.png, return rel path or None."""
        path = os.path.join(SHOT_DIR, tag + ".png")
        try:
            self.page.screenshot(path=path, full_page=full_page, timeout=4000)
            return "screenshots/" + tag + ".png"
        except Exception as e:
            self.error = "screenshot failed: %s" % (str(e).splitlines()[0] if str(e) else repr(e))
            return None

    def events(self):
        return {
            "console": self.console,
            "pageerrors": self.pageerrors,
            "requestfailed": self.failed,
            "bad_responses": self.bad_responses,
        }

    def settle(self, ms=600):
        try:
            self.page.wait_for_timeout(ms)
        except Exception:
            pass
