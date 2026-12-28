"""Compatibility shim for running Python Playwright inside the DSH Windows sandbox.

The sandbox denies creation of the overlapped duplex named pipes that asyncio's
ProactorEventLoop uses for child-process stdio, so `asyncio.create_subprocess_exec`
raises PermissionError when Playwright tries to launch its bundled Node driver.
Plain `subprocess.Popen` pipes are allowed.  This tiny shim replaces Playwright's
driver launch (only that call path) with a Popen-backed object exposing the two
attributes Playwright's PipeTransport uses: `.stdout` (an asyncio.StreamReader fed
by a reader thread) and `.stdin` (a blocking writer), plus an async `.communicate()`.

It changes nothing about the browser or the application under test.
"""
from __future__ import annotations

import asyncio
import subprocess
import sys
import threading


class _BlockingWriter:
    def __init__(self, pipe):
        self._pipe = pipe
        self.closed = False

    def write(self, data: bytes) -> None:
        if self.closed:
            return
        self._pipe.write(data)
        self._pipe.flush()

    def close(self) -> None:
        if self.closed:
            return
        self.closed = True
        try:
            self._pipe.close()
        except Exception:
            pass

    def is_closing(self) -> bool:
        return self.closed

    async def drain(self) -> None:  # pragma: no cover - not used by PipeTransport
        return None


class _PopenProcess:
    def __init__(self, popen: subprocess.Popen, loop: asyncio.AbstractEventLoop, limit: int):
        self._popen = popen
        self._loop = loop
        self.returncode = None
        self.stdin = _BlockingWriter(popen.stdin)
        self.stdout = asyncio.StreamReader(limit=limit)
        self.stderr = None

        def pump() -> None:
            try:
                while True:
                    chunk = popen.stdout.read1(16384)
                    if not chunk:
                        break
                    loop.call_soon_threadsafe(self.stdout.feed_data, chunk)
            except Exception as exc:  # pragma: no cover
                loop.call_soon_threadsafe(self.stdout.set_exception, exc)
            finally:
                try:
                    loop.call_soon_threadsafe(self.stdout.feed_eof)
                except RuntimeError:
                    pass

        self._thread = threading.Thread(target=pump, name="pw-driver-stdout", daemon=True)
        self._thread.start()

    async def communicate(self, *args, **kwargs):
        await self._loop.run_in_executor(None, self._popen.wait)
        self.returncode = self._popen.returncode
        self._thread.join(timeout=2)
        return (b"", b"")

    def terminate(self) -> None:
        try:
            self._popen.terminate()
        except Exception:
            pass

    def kill(self) -> None:
        try:
            self._popen.kill()
        except Exception:
            pass

    async def wait(self) -> int:
        await self._loop.run_in_executor(None, self._popen.wait)
        self.returncode = self._popen.returncode
        return self.returncode


_installed = False


def install() -> None:
    """Patch asyncio.create_subprocess_exec so Playwright's driver launch works."""
    global _installed
    if _installed:
        return
    if sys.platform != "win32":
        _installed = True
        return
    real_create_subprocess_exec = asyncio.create_subprocess_exec

    async def create_subprocess_exec(program, *args, **kw):  # type: ignore[no-untyped-def]
        stdin = kw.pop("stdin", None)
        stdout = kw.pop("stdout", None)
        stderr = kw.pop("stderr", None)
        limit = kw.pop("limit", 32768)
        env = kw.pop("env", None)
        startupinfo = kw.pop("startupinfo", None)
        # Only intercept the Playwright driver command ("node ... run-driver").
        cmd = [program, *args]
        if not (len(cmd) >= 2 and str(cmd[-1]) == "run-driver"):
            kw.update(stdin=stdin, stdout=stdout, stderr=stderr)
            return await real_create_subprocess_exec(program, *args, **kw)

        popen = subprocess.Popen(
            cmd,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=stderr,
            env=env,
            startupinfo=startupinfo,
        )
        loop = asyncio.get_running_loop()
        return _PopenProcess(popen, loop, limit)

    asyncio.create_subprocess_exec = create_subprocess_exec  # type: ignore[assignment]
    _installed = True


if __name__ == "__main__":
    install()
    from playwright.sync_api import sync_playwright

    EDGE = r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe"
    with sync_playwright() as p:
        b = p.chromium.launch(executable_path=EDGE, headless=True)
        print("LAUNCHED", b.browser_type.name, b.version)
        pg = b.new_page()
        pg.goto("http://127.0.0.1:18000/connections", wait_until="domcontentloaded")
        pg.wait_for_timeout(1500)
        print("TITLE", pg.title(), "URL", pg.url)
        print("BODY", pg.locator("body").inner_text()[:300].replace("\n", " | "))
        b.close()
    print("SHIM OK")
