#!/usr/bin/env python3
"""Same-origin reverse proxy for CUA-driven E2E against the Omni Console web UI.

Why: the DSH sandbox blocks Playwright/Chrome launch, so QA drives the real Edge
window through CUA. This loopback proxy forwards every request to the target
instance (default http://127.0.0.1:18000), logs all HTTP traffic, and injects a
tiny reporter script into HTML so page errors / console.error / DOM state are
POSTed back to /__qa/log (stored under logs/proxy). Same-origin proxying avoids
CORS issues and gives a clean localStorage per proxy origin.

Usage: python qa_proxy.py [--port 18998] [--upstream http://127.0.0.1:18000]
"""
import argparse
import http.client
import json
import os
import threading
import time
import urllib.parse
from http.server import ThreadingHTTPServer, BaseHTTPRequestHandler

ROOT = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.join(ROOT, "logs", "proxy")
os.makedirs(OUT, exist_ok=True)
LOG = os.path.join(OUT, "events.jsonl")
LOCK = threading.Lock()
UP = {"host": "127.0.0.1", "port": 18000}

INJECT = """<script src="/__qa/inject.js"></script>"""

INJECT_JS = r"""
(function(){
  var L=function(o){ try{ o.t=Date.now(); fetch('/__qa/log',{method:'POST',headers:{'Content-Type':'text/plain'},body:JSON.stringify(o)}).catch(function(){}); }catch(e){} };
  window.__qaLog=L;
  window.addEventListener('error', function(e){
    var err=e.error||{};
    L({kind:'error',msg:String(e.message||''),file:String(e.filename||''),line:e.lineno,col:e.colno,stack:String(err.stack||'')});
  }, true);
  window.addEventListener('unhandledrejection', function(e){
    var r=e.reason||{};
    L({kind:'rejection',msg:String(r.message||r),stack:String(r.stack||'')});
  });
  var ce=console.error;
  console.error=function(){
    try{
      var a=[].slice.call(arguments).map(function(x){ try{return typeof x==='string'?x:(x&&x.stack)||JSON.stringify(x)}catch(_){return String(x)} });
      L({kind:'console.error',msg:a.join(' ').slice(0,3000)});
    }catch(_){}
    return ce.apply(console,arguments);
  };
  function dom(tag){
    try{
      var r=document.getElementById('root');
      L({kind:'domcheck',tag:tag,href:location.href,title:document.title,rootLen:r?r.innerHTML.length:-1,rootHead:r?r.innerHTML.slice(0,1500):'',text:document.body.innerText.slice(0,2000),ls:Object.keys(localStorage),res:performance.getEntriesByType('resource').map(function(e){return e.name.split('/').pop().slice(0,60)+':'+Math.round(e.duration)}).slice(-30)});
    }catch(_){}
  }
  document.addEventListener('DOMContentLoaded',function(){ setTimeout(function(){dom('dcl+2s')},2000); });
  window.addEventListener('load',function(){ setTimeout(function(){dom('load+1s')},1000); });
  if (window.top === window) try{
    var __last=Number(sessionStorage.getItem('__qaLast')||0);
    setInterval(function(){
      fetch('/__qa/cmd?after='+__last,{cache:'no-store'}).then(function(r){return r.json()}).then(function(c){
        if(c && c.id && c.id>__last){
          __last=c.id; try{sessionStorage.setItem('__qaLast',String(__last))}catch(_){}
          var R=function(o){ try{ fetch('/__qa/result',{method:'POST',headers:{'Content-Type':'text/plain'},body:JSON.stringify(o)}).catch(function(){}); }catch(_){} };
          try{
            var f=new Function('return (async()=>{'+c.code+'\n})()');
            Promise.resolve(f()).then(function(v){ var s; try{s=JSON.stringify(v)}catch(_){s=String(v)} R({id:c.id,ok:true,value:s}); })
              .catch(function(e){ R({id:c.id,ok:false,error:String(e&&e.stack||e)}); });
          }catch(e){ R({id:c.id,ok:false,error:String(e&&e.stack||e)}); }
        }
      }).catch(function(){});
    }, 500);
  }catch(_){}
})();
"""


class H(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *a):
        pass

    def _json(self, obj, code=200):
        b = json.dumps(obj, ensure_ascii=False).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(b)))
        self.end_headers()
        self.wfile.write(b)

    def _log_event(self, ev):
        with LOCK:
            with open(LOG, "a", encoding="utf-8") as f:
                f.write(json.dumps(ev, ensure_ascii=False) + "\n")

    def _handle(self):
        u = urllib.parse.urlparse(self.path)
        if u.path == "/__qa/inject.js":
            b = INJECT_JS.encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/javascript; charset=utf-8")
            self.send_header("Content-Length", str(len(b)))
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            self.wfile.write(b)
            return
        if u.path == "/__qa/log":
            try:
                n = int(self.headers.get("Content-Length", 0) or 0)
                raw = self.rfile.read(n) if n else b""
                ev = json.loads(raw.decode("utf-8", "replace"))
                self._log_event({"t": time.time(), "kind": "browser", "ev": ev})
            except Exception as e:  # noqa: BLE001
                self._log_event({"t": time.time(), "kind": "qa-bad-log", "err": str(e)})
            b = b"ok"
            self.send_response(200)
            self.send_header("Content-Length", "2")
            self.end_headers()
            self.wfile.write(b)
            return
        if u.path == "/__qa/cmd":
            after = int((urllib.parse.parse_qs(u.query).get("after") or ["0"])[0] or 0)
            try:
                with LOCK:
                    with open(os.path.join(OUT, "cmd.json"), encoding="utf-8") as f:
                        cmd = json.load(f)
            except Exception:  # noqa: BLE001
                cmd = None
            if cmd and int(cmd.get("id", 0)) > after:
                self._json({"id": cmd["id"], "code": cmd["code"]})
            else:
                self._json({"id": after})
            return
        if u.path == "/__qa/result":
            n = int(self.headers.get("Content-Length", 0) or 0)
            raw = self.rfile.read(n) if n else b""
            with LOCK:
                with open(os.path.join(OUT, "results.jsonl"), "a", encoding="utf-8") as f:
                    f.write(raw.decode("utf-8", "replace") + "\n")
            self.send_response(200)
            self.send_header("Content-Length", "2")
            self.end_headers()
            self.wfile.write(b"ok")
            return
        if u.path == "/__qa/events":
            try:
                data = open(LOG, "rb").read()
            except OSError:
                data = b""
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
            return

        n = int(self.headers.get("Content-Length", 0) or 0)
        body = self.rfile.read(n) if n else None
        fwd = {}
        for k, v in self.headers.items():
            if k.lower() in ("host", "connection", "transfer-encoding", "accept-encoding", "content-length"):
                continue
            fwd[k] = v
        fwd["Host"] = f"{UP['host']}:{UP['port']}"
        fwd["Accept-Encoding"] = "identity"
        t0 = time.time()
        try:
            conn = http.client.HTTPConnection(UP["host"], UP["port"], timeout=120)
            conn.request(self.command, self.path, body=body, headers=fwd)
            resp = conn.getresponse()
            data = resp.read()
            status = resp.status
            ctype = resp.getheader("Content-Type") or ""
            if ctype.startswith("text/html"):
                text = data.decode("utf-8", "replace")
                if "<head>" in text:
                    text = text.replace("<head>", "<head>" + INJECT, 1)
                else:
                    text = INJECT + text
                data = text.encode("utf-8")
            self.send_response(status)
            for k, v in resp.getheaders():
                kl = k.lower()
                if kl in ("transfer-encoding", "connection", "content-length", "content-encoding"):
                    continue
                if kl == "content-type":
                    v = ctype
                self.send_header(k, v)
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
            self._log_event({"t": t0, "kind": "http", "method": self.command, "path": self.path, "status": status, "ms": round((time.time() - t0) * 1000), "bytes": len(data), "ctype": ctype.split(";")[0]})
        except Exception as e:  # noqa: BLE001
            self._log_event({"t": t0, "kind": "http-error", "method": self.command, "path": self.path, "err": repr(e)})
            try:
                self.send_response(502)
                self.send_header("Content-Length", "4")
                self.end_headers()
                self.wfile.write(b"502?")
            except Exception:  # noqa: BLE001
                pass

    do_GET = do_POST = do_PUT = do_DELETE = do_PATCH = do_OPTIONS = _handle


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--port", type=int, default=18998)
    ap.add_argument("--upstream", default="http://127.0.0.1:18000")
    a = ap.parse_args()
    u = urllib.parse.urlparse(a.upstream)
    UP["host"], UP["port"] = u.hostname or "127.0.0.1", u.port or 18000
    print(f"proxy on http://127.0.0.1:{a.port} -> {a.upstream}", flush=True)
    ThreadingHTTPServer(("127.0.0.1", a.port), H).serve_forever()


if __name__ == "__main__":
    main()
