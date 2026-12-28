"""Static asset delivery on 18000: sizes, compression, caching headers, TTFB.

Uses RawSession so wire size is the actual bytes on the socket (requests would
auto-decompress gzip).  Writes summary_static_assets.json and
raw/static_assets_samples.jsonl.
"""
from __future__ import annotations

import gzip
import json
import re
import time
from datetime import datetime

from perf_lib import OUT, RAW, pct
from raw_http import RawSession

HOST, PORT = "127.0.0.1", 18000
samples_path = RAW / "static_assets_samples.jsonl"
samples_path.write_text("", encoding="utf-8")


def decode(b, h):
    if h.get("content-encoding", "").lower() == "gzip":
        return gzip.decompress(b)
    return b


def brief(h):
    keep = ("content-type", "content-encoding", "cache-control", "etag", "last-modified",
            "vary", "content-length", "accept-ranges")
    return {k: h[k] for k in keep if k in h}


def main():
    rs = RawSession(HOST, PORT)
    st, gz = rs.request("GET", "/", headers={"Accept-Encoding": "gzip"})
    hg = rs.last_headers
    gz_text = decode(gz, hg).decode("utf-8", "replace")
    st0, plain = rs.request("GET", "/", headers={"Accept-Encoding": "identity"})
    hp = rs.last_headers

    index_info = {"status": st, "gzip_wire_bytes": len(gz), "identity_bytes": len(plain),
                  "gzip_headers": brief(hg), "identity_headers": brief(hp)}
    print("index:", index_info)
    refs = sorted(set(re.findall(r'(?:src|href)="(/[^"]+)"', gz_text)))
    print("refs:", refs)

    assets = []
    for p in refs:
        st, b = rs.request("GET", p, headers={"Accept-Encoding": "gzip"})
        h = rs.last_headers
        dec = decode(b, h)
        assets.append({"path": p, "status": st, "wire_bytes": len(b),
                       "decoded_bytes": len(dec), "encoding": h.get("content-encoding"),
                       "headers": brief(h)})
        print(assets[-1]["path"], st, len(b), "->", len(dec), h.get("content-encoding"), h.get("cache-control"))

    # discover lazy chunks referenced by entry JS
    entry = next((a["path"] for a in assets if a["path"].endswith(".js") and "/index-" in a["path"]), None)
    chunks = set()
    if entry:
        _st_entry, _b_entry = rs.request("GET", entry, headers={"Accept-Encoding": "gzip"})
        body = decode(_b_entry, rs.last_headers).decode("utf-8", "replace")
        for m in re.findall(r'["\']\.?/?assets/([A-Za-z0-9_\-\.]+\.(?:js|css|woff2?|png|svg))["\']', body):
            chunks.add("/assets/" + m)
        for a in assets:
            chunks.discard(a["path"])
        print("chunk-like paths referenced:", len(chunks))
        for p in sorted(chunks):
            st, b = rs.request("GET", p, headers={"Accept-Encoding": "gzip"})
            h = rs.last_headers
            dec = decode(b, h)
            assets.append({"path": p, "status": st, "wire_bytes": len(b), "decoded_bytes": len(dec),
                           "encoding": h.get("content-encoding"), "headers": brief(h), "from_entry_js": True})

    # conditional GET (ETag) for one asset, and cache header behaviour for index
    cond = None
    etag_asset = next((a for a in assets if a["headers"].get("etag")), None)
    if etag_asset:
        st, b = rs.request("GET", etag_asset["path"], headers={"If-None-Match": etag_asset["headers"]["etag"]})
        cond = {"path": etag_asset["path"], "status": st, "bytes": len(b), "headers": brief(rs.last_headers)}
        print("conditional GET:", cond)

    # serial latency of main delivery path (gzip), 20 reps each
    lat = []
    main_paths = ["/"] + [a["path"] for a in assets[:4]]
    for p in main_paths:
        arr = []
        for i in range(20):
            t0 = time.perf_counter()
            st, b = rs.request("GET", p, headers={"Accept-Encoding": "gzip"})
            ms = (time.perf_counter() - t0) * 1000
            arr.append(round(ms, 3))
            with samples_path.open("a", encoding="utf-8") as f:
                f.write(json.dumps({"path": p, "i": i, "status": st, "wire_bytes": len(b), "ms": round(ms, 3),
                                    "ts": datetime.now().astimezone().isoformat(timespec="milliseconds")}) + "\n")
        lat.append({"path": p, "n": 20, "p50": round(pct(arr, 50), 3), "p95": round(pct(arr, 95), 3),
                    "max": max(arr), "mean": round(sum(arr) / len(arr), 3)})
    rs.close()
    print("latency:", json.dumps(lat, ensure_ascii=False))

    summary = {"generated_at": datetime.now().astimezone().isoformat(timespec="seconds"), "base": f"http://{HOST}:{PORT}",
               "index": index_info, "assets": assets, "conditional_get": cond,
               "serial_latency_ms": lat,
               "totals": {"asset_count": len(assets), "wire_bytes": sum(a["wire_bytes"] for a in assets),
                          "decoded_bytes": sum(a["decoded_bytes"] for a in assets),
                          "gzip_wire_bytes_all_assets": sum(a["wire_bytes"] for a in assets if a["encoding"] == "gzip")}}
    (OUT / "summary_static_assets.json").write_text(json.dumps(summary, ensure_ascii=False, indent=2), encoding="utf-8")
    print("wrote summary_static_assets.json; assets:", len(assets), "totals:", summary["totals"])


if __name__ == "__main__":
    main()
