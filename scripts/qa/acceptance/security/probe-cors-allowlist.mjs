#!/usr/bin/env node
// Supplementary CORS check (read-only, 18002 only): the task brief names the
// configured allowlist origin https://allowed.example.test. Verify allowlist
// positives and suffix-spoof negatives without re-running the whole suite.
import http from 'node:http';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(HERE, '../../../..');
const RAW = path.join(ROOT, 'docs/qa/acceptance-2026-12-24/security/raw');
const EV = path.join(RAW, 'http-evidence-cors-allowlist.jsonl');
const OUT = path.join(RAW, 'results-cors-allowlist.json');

const ALLOWED = 'https://allowed.example.test';
let seq = 0;
const records = [];
const results = [];

function request(method, urlPath, headers) {
  return new Promise((resolve) => {
    const t0 = process.hrtime.bigint();
    const req = http.request({ host: 'localhost', port: 18002, method, path: urlPath, headers, timeout: 30000 }, (res) => {
      const chunks = [];
      res.on('data', (c) => chunks.push(c));
      res.on('end', () => {
        const ms = Number(process.hrtime.bigint() - t0) / 1e6;
        const rec = {
          seq: ++seq, ts: new Date().toISOString(), label: '', method, path: urlPath,
          auth: null, reqHeaders: { ...headers }, status: res.statusCode, durationMs: ms,
          respHeaders: res.headers, respBody: Buffer.concat(chunks).toString('utf8'), respBodyTruncated: false,
        };
        records.push(rec);
        resolve(rec);
      });
    });
    req.on('error', (e) => resolve({ error: String(e) }));
    req.end();
  });
}

function verdict(id, title, pass, detail) {
  results.push({ id, title, status: pass ? 'pass' : 'fail', detail });
}

const pfAllowed = await request('OPTIONS', '/api/auth/login', {
  Origin: ALLOWED, 'Access-Control-Request-Method': 'POST',
  'Access-Control-Request-Headers': 'authorization,content-type',
});
pfAllowed.label = 'CORS allowlist preflight for configured allowed origin';
const acaoAllowed = pfAllowed.respHeaders['access-control-allow-origin'];
verdict('SEC-CORS-08', '任务说明中的已配置白名单 Origin https://allowed.example.test 的预检被允许（精确回显 + Vary）',
  [200, 204].includes(pfAllowed.status) && acaoAllowed === ALLOWED &&
  String(pfAllowed.respHeaders.vary || '').toLowerCase().includes('origin') &&
  pfAllowed.respHeaders['access-control-allow-credentials'] === undefined,
  { seq: pfAllowed.seq, status: pfAllowed.status, acao: acaoAllowed, vary: pfAllowed.respHeaders.vary,
    methods: pfAllowed.respHeaders['access-control-allow-methods'], allowHeaders: pfAllowed.respHeaders['access-control-allow-headers'] });

const getAllowed = await request('GET', '/api/auth/mode', { Origin: ALLOWED });
getAllowed.label = 'CORS allowlist simple GET from configured allowed origin';
const acaoGet = getAllowed.respHeaders['access-control-allow-origin'];
verdict('SEC-CORS-09', '白名单 Origin 的实际请求精确回显，不返回 Access-Control-Allow-Credentials',
  getAllowed.status === 200 && acaoGet === ALLOWED && getAllowed.respHeaders['access-control-allow-credentials'] === undefined,
  { seq: getAllowed.seq, status: getAllowed.status, acao: acaoGet, vary: getAllowed.respHeaders.vary });

const suffixEvil = ALLOWED + '.evil.example';
const pfSuffix = await request('OPTIONS', '/api/auth/login', {
  Origin: suffixEvil, 'Access-Control-Request-Method': 'POST',
  'Access-Control-Request-Headers': 'authorization,content-type',
});
pfSuffix.label = 'CORS allowlist suffix-spoof preflight (allowed + .evil.example)';
verdict('SEC-CORS-10', '允许的 Origin 后加 .evil.example 后缀不会通过白名单',
  pfSuffix.status === 403 && !pfSuffix.respHeaders['access-control-allow-origin'],
  { seq: pfSuffix.seq, status: pfSuffix.status, acao: pfSuffix.respHeaders['access-control-allow-origin'] || null });

const getSuffix = await request('GET', '/api/auth/mode', { Origin: suffixEvil });
getSuffix.label = 'CORS allowlist suffix-spoof actual GET';
verdict('SEC-CORS-11', '允许的 Origin 后加后缀的实际请求无 ACAO',
  !getSuffix.respHeaders['access-control-allow-origin'],
  { seq: getSuffix.seq, status: getSuffix.status, acao: getSuffix.respHeaders['access-control-allow-origin'] || null });

fs.writeFileSync(EV, records.map((r) => JSON.stringify(r)).join('\n') + '\n');
fs.writeFileSync(OUT, JSON.stringify({
  startedAt: new Date().toISOString(), target: 'http://localhost:18002',
  suite: 'cors-allowlist-supplement', total: results.length,
  passed: results.filter((r) => r.status === 'pass').length,
  failed: results.filter((r) => r.status === 'fail').length,
  cases: results,
}, null, 2) + '\n');
console.log(JSON.stringify(results, null, 2));
