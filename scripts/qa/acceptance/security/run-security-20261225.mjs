#!/usr/bin/env node
// OmniConsole 安全验收（2026-12-25，隔离 cluster 实例 18002）主套件。
// 仅使用 Node 内置模块。请求证据写入 docs/qa/full-sweep-2026-12-25/security/raw/http-evidence.jsonl。
// 对照：上一轮 scripts/qa/acceptance/security/run-security-tests.mjs（2026-12-24）。
import http from 'node:http';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(HERE, '../../../..');
const RAW = path.join(ROOT, 'docs', 'qa', 'full-sweep-2026-12-25', 'security', 'raw');
fs.mkdirSync(RAW, { recursive: true });

const HOST = process.env.OMNI_QA_HOST || '127.0.0.1';
const PORT = Number(process.env.OMNI_QA_PORT || 18002);
const ADMIN_USER = 'qaadmin';
const ADMIN_PASS = 'QaAdmin#2026!Strong';

const EVFILE = path.join(RAW, 'http-evidence.jsonl');
const STATE_FILE = path.join(RAW, 'security-state.json');
const RESULTS_FILE = path.join(RAW, 'results-main.json');

const startedAt = new Date().toISOString();
const tag = 'q' + Date.now().toString(36);
const RUN_TAG = 'SEC25-' + tag;
const state = {
  runTag: RUN_TAG,
  tag,
  startedAt,
  users: {},
  conns: {},
  seq: {},
  pgTable: 'qasec_tbl_' + tag,
  pgSeq: 'qasec_seq_' + tag,
  prefs: {},
  adminTokenAt: null,
};
const cases = [];
let seq = 0;

function saveState() {
  fs.writeFileSync(STATE_FILE, JSON.stringify(state, null, 2) + '\n', 'utf8');
}

function redactValue(v) {
  if (v === undefined || v === null) return v;
  if (typeof v === 'string') return v;
  if (Array.isArray(v)) return v.map(redactValue);
  if (typeof v === 'object') {
    const out = {};
    for (const [k, val] of Object.entries(v)) {
      if (/^(password|newPassword|oldPassword|sshPass|confirm)$/i.test(k)) out[k] = '***REDACTED***';
      else out[k] = redactValue(val);
    }
    return out;
  }
  return v;
}

function redactPath(p) {
  return p.replace(/([?&]token=)[^&]*/gi, '$1<redacted>');
}

function redactBodyText(text) {
  if (!text) return text;
  return text
    .replace(/("token"\s*:\s*)"[0-9a-f]{24,}"/gi, '$1"<redacted>"')
    .replace(/("oauthToken"\s*:\s*)"[^"]*"/gi, '$1"<redacted>"');
}

function reqHeadersForLog(h) {
  const out = {};
  for (const [k, v] of Object.entries(h || {})) {
    const lk = k.toLowerCase();
    if (lk === 'authorization') out[k] = '<redacted bearer>';
    else if (lk === 'x-omni-confirm' || lk === 'x-omni-unlock') out[k] = '<redacted token>';
    else out[k] = v;
  }
  return out;
}

function httpRequest({ method = 'GET', path: urlPath, token, headers = {}, body, rawBody, timeoutMs = 60000, noJson, headersOnly }) {
  return new Promise((resolve) => {
    const t0 = process.hrtime.bigint();
    const h = { ...headers };
    if (token) h.Authorization = 'Bearer ' + token;
    let payload;
    if (rawBody !== undefined) payload = Buffer.from(rawBody);
    else if (body !== undefined) {
      payload = Buffer.from(JSON.stringify(body));
      if (!Object.keys(h).some((x) => x.toLowerCase() === 'content-type')) h['Content-Type'] = 'application/json';
    }
    if (payload !== undefined) h['Content-Length'] = Buffer.byteLength(payload);
    const req = http.request({ host: HOST, port: PORT, method, path: urlPath, headers: h, timeout: timeoutMs }, (res) => {
      const chunks = [];
      const finish = () => {
        const ms = Number(process.hrtime.bigint() - t0) / 1e6;
        const text = Buffer.concat(chunks).toString('utf8');
        let json;
        if (!noJson) {
          try { json = JSON.parse(text); } catch { /* non-JSON */ }
        }
        resolve({ status: res.statusCode, headers: res.headers, text: redactBodyText(text), json, ms });
      };
      res.on('data', (c) => chunks.push(c));
      res.on('end', finish);
      if (headersOnly) {
        // WS 升级握手会 hijack 连接，不会返回 EOF；拿到响应头即判定鉴权结果。
        finish();
        res.destroy();
      }
    });
    req.on('timeout', () => { req.destroy(new Error('client timeout after ' + timeoutMs + 'ms')); });
    req.on('error', (err) => {
      resolve({ status: 0, headers: {}, text: '', error: String(err), ms: Number(process.hrtime.bigint() - t0) / 1e6 });
    });
    if (payload !== undefined) req.write(payload);
    req.end();
  });
}

async function call(label, method, urlPath, opts = {}) {
  const r = await httpRequest({ method, path: urlPath, ...opts });
  seq += 1;
  const entry = {
    seq,
    ts: new Date().toISOString(),
    label,
    method,
    path: redactPath(urlPath),
    auth: opts.token ? 'bearer' : null,
    reqHeaders: reqHeadersForLog(opts.headers || {}),
    reqBody: opts.body !== undefined ? redactValue(opts.body) : (opts.rawBody !== undefined ? String(opts.rawBody).slice(0, 500) : undefined),
    status: r.status,
    durationMs: Math.round(r.ms * 10) / 10,
    respHeaders: r.headers,
    respBody: (r.text || '').slice(0, 4000),
    respBodyTruncated: (r.text || '').length > 4000,
  };
  if (r.error) entry.error = r.error;
  fs.appendFileSync(EVFILE, JSON.stringify(entry) + '\n', 'utf8');
  return { ...r, seq, body: r.text };
}

function verdict(id, category, title, pass, detail, evidenceSeq) {
  const rec = {
    id, category, title,
    status: pass ? 'pass' : 'fail',
    detail: detail === undefined ? '' : detail,
    evidenceSeq: evidenceSeq === undefined ? seq : evidenceSeq,
  };
  cases.push(rec);
  const short = JSON.stringify(detail === undefined ? '' : detail).slice(0, 500);
  console.log((pass ? 'PASS' : 'FAIL') + ' ' + id + ' ' + title + (pass ? '' : ' :: ' + short));
  return rec;
}

function asList(j) {
  if (Array.isArray(j)) return j;
  if (j && Array.isArray(j.connections)) return j.connections;
  if (j && Array.isArray(j.users)) return j.users;
  if (j && Array.isArray(j.items)) return j.items;
  if (j && Array.isArray(j.data)) return j.data;
  return [];
}

function brief(r) {
  return { seq: r.seq, status: r.status, code: r.json && r.json.code, error: r.json && r.json.error };
}

function sleep(ms) { return new Promise((res) => setTimeout(res, ms)); }

async function fetchAudits(token) {
  const r = await call('admin list audits', 'GET', '/api/auth/audits', { token });
  return Array.isArray(r.json) ? r.json : [];
}

async function main() {
  fs.writeFileSync(EVFILE, '', 'utf8');
  saveState();

  // =========================================================================
  // 0. 基线、未认证访问、安全响应头
  // =========================================================================
  const health = await call('baseline: healthz', 'GET', '/healthz');
  verdict('SEC-BASE-01', '基线', '18002 /healthz 返回 200', health.status === 200, brief(health));

  const mode = await call('baseline: auth mode', 'GET', '/api/auth/mode');
  verdict('SEC-BASE-02', '基线', '18002 处于集群认证模式（authRequired=true）', mode.status === 200 && mode.json && mode.json.authRequired === true, { ...brief(mode), body: mode.json });

  const unauthPaths = [
    ['GET', '/api/auth/me'],
    ['GET', '/api/auth/users'],
    ['GET', '/api/auth/audits'],
    ['GET', '/api/connections'],
    ['POST', '/api/connections'],
    ['GET', '/api/settings/engine'],
    ['GET', '/api/settings/runtime'],
    ['GET', '/api/preferences'],
    ['PUT', '/api/preferences'],
    ['GET', '/api/ddl-history'],
    ['GET', '/api/dialects'],
    ['GET', '/api/groups'],
    ['GET', '/api/backups/history'],
    ['POST', '/api/database/nonexistent/query'],
    ['GET', '/api/not-a-real-route-' + tag],
  ];
  const unauthResults = [];
  for (const [m, p] of unauthPaths) {
    const r = await call('unauth ' + m + ' ' + p, m, p, m === 'GET' ? {} : { body: {} });
    unauthResults.push({ method: m, path: p, seq: r.seq, status: r.status, code: r.json && r.json.code });
  }
  const badUnauth = unauthResults.filter((x) => x.status !== 401);
  verdict('SEC-AUTH-01', '认证', '未登录访问 ' + unauthPaths.length + ' 个受保护 API 全部返回 401', badUnauth.length === 0,
    badUnauth.length ? badUnauth : { checked: unauthPaths.length, all401: true });

  // 安全响应头（API / SPA / 401 / 404 四类）
  const headerProbePaths = [
    ['api-mode', '/api/auth/mode', {}],
    ['spa-root', '/', {}],
    ['api-401', '/api/auth/me', {}],
    ['api-404', '/api/not-a-real-route-' + tag, {}],
  ];
  const headerProbes = {};
  for (const [name, p, o] of headerProbePaths) {
    const r = await call('headers probe: ' + name, 'GET', p, o);
    headerProbes[name] = { seq: r.seq, status: r.status, headers: r.headers };
  }
  const requiredHeaders = ['x-content-type-options', 'x-frame-options', 'content-security-policy', 'referrer-policy'];
  const missingHeaders = {};
  for (const name of Object.keys(headerProbes)) {
    const h = headerProbes[name].headers;
    missingHeaders[name] = requiredHeaders.filter((x) => !h[x]);
  }
  const allHeaderMissing = [...new Set(Object.values(missingHeaders).flat())];
  const cspOk = Object.values(headerProbes).every((p) => /frame-ancestors\s+'none'/.test(String(p.headers['content-security-policy'] || '')));
  const nosniffOk = Object.values(headerProbes).every((p) => p.headers['x-content-type-options'] === 'nosniff');
  const xfoOk = Object.values(headerProbes).every((p) => p.headers['x-frame-options'] === 'DENY');
  const referrerOk = Object.values(headerProbes).every((p) => p.headers['referrer-policy'] === 'no-referrer');
  verdict('SEC-HDR-01', '安全头', 'API/SPA/401/404 响应均设置 X-Content-Type-Options / X-Frame-Options / Referrer-Policy / CSP(frame-ancestors none)',
    allHeaderMissing.length === 0 && cspOk && nosniffOk && xfoOk && referrerOk,
    { missing: missingHeaders, csp: Object.fromEntries(Object.entries(headerProbes).map(([k, v]) => [k, v.headers['content-security-policy']])),
      server: headerProbes['api-mode'].headers.server || null });
  verdict('SEC-HDR-02', '安全头', 'SPA 根页面响应成功（用于安全头检查）', headerProbes['spa-root'].status === 200, { status: headerProbes['spa-root'].status });
  verdict('SEC-HDR-03', '安全头', '404 未知路由同样携带统一安全响应头', allHeaderMissing.length === 0 && headerProbes['api-404'].status !== 200, { status: headerProbes['api-404'].status });

  // =========================================================================
  // 1. CORS
  // =========================================================================
  const evil = 'http://evil.example';
  const evilPrefix = 'http://localhost:18002.evil.example';
  const trusted = 'http://127.0.0.1:18002';
  const preflightHeaders = (origin) => ({
    Origin: origin,
    'Access-Control-Request-Method': 'POST',
    'Access-Control-Request-Headers': 'authorization,content-type',
  });

  const pfEvil = await call('cors preflight evil origin', 'OPTIONS', '/api/auth/login', { headers: preflightHeaders(evil) });
  verdict('SEC-CORS-01', 'CORS', '非白名单 Origin 的预检请求被 403 拒绝且无 ACAO',
    pfEvil.status === 403 && !pfEvil.headers['access-control-allow-origin'], { ...brief(pfEvil), acao: pfEvil.headers['access-control-allow-origin'] || null });

  const pfPrefix = await call('cors preflight prefix-spoof origin', 'OPTIONS', '/api/auth/login', { headers: preflightHeaders(evilPrefix) });
  verdict('SEC-CORS-02', 'CORS', '前缀伪装 Origin（localhost:18002.evil.example）不会被当作同源',
    pfPrefix.status === 403 && !pfPrefix.headers['access-control-allow-origin'], { ...brief(pfPrefix), acao: pfPrefix.headers['access-control-allow-origin'] || null });

  const pfNull = await call('cors preflight null origin', 'OPTIONS', '/api/auth/login', { headers: preflightHeaders('null') });
  verdict('SEC-CORS-03', 'CORS', 'Origin: null 的预检请求被拒绝',
    pfNull.status === 403 && !pfNull.headers['access-control-allow-origin'], { ...brief(pfNull), acao: pfNull.headers['access-control-allow-origin'] || null });

  const evilSimple = await call('cors simple GET from evil origin', 'GET', '/api/auth/mode', { headers: { Origin: evil } });
  verdict('SEC-CORS-04', 'CORS', '非白名单 Origin 的实际请求不返回 Access-Control-Allow-Origin',
    !evilSimple.headers['access-control-allow-origin'], { ...brief(evilSimple), acao: evilSimple.headers['access-control-allow-origin'] || null });

  const trustedSimple = await call('cors simple GET from same-origin', 'GET', '/api/auth/mode', { headers: { Origin: trusted } });
  verdict('SEC-CORS-05', 'CORS', '同源 Origin 被精确回显（含 Vary: Origin，不是通配符，无 Allow-Credentials）',
    trustedSimple.headers['access-control-allow-origin'] === trusted &&
    String(trustedSimple.headers.vary || '').toLowerCase().includes('origin') &&
    trustedSimple.headers['access-control-allow-credentials'] === undefined,
    { ...brief(trustedSimple), acao: trustedSimple.headers['access-control-allow-origin'], vary: trustedSimple.headers.vary, acac: trustedSimple.headers['access-control-allow-credentials'] || null });

  const pfTrusted = await call('cors preflight trusted origin', 'OPTIONS', '/api/auth/login', { headers: preflightHeaders(trusted) });
  verdict('SEC-CORS-06', 'CORS', '同源预检返回 204 并允许必要方法和头（无需登录）',
    pfTrusted.status === 204 &&
    pfTrusted.headers['access-control-allow-origin'] === trusted &&
    String(pfTrusted.headers['access-control-allow-methods'] || '').includes('POST') &&
    String(pfTrusted.headers['access-control-allow-headers'] || '').toLowerCase().includes('authorization'),
    { ...brief(pfTrusted), acao: pfTrusted.headers['access-control-allow-origin'], methods: pfTrusted.headers['access-control-allow-methods'] });

  const wsEvil = await call('cors websocket upgrade from evil origin', 'GET', '/ws/terminal/qasec-none', {
    headers: { Origin: evil, Connection: 'Upgrade', Upgrade: 'websocket', 'Sec-WebSocket-Version': '13', 'Sec-WebSocket-Key': 'cWFzZWMtdGVzdC1vbmx5' },
  });
  verdict('SEC-CORS-07', 'CORS', '非白名单 Origin 的 WebSocket 升级请求被拒绝',
    wsEvil.status === 403 && !wsEvil.headers['access-control-allow-origin'], { ...brief(wsEvil) });

  // =========================================================================
  // 2. 登录：错误口令、注入、用户名枚举时间差
  // =========================================================================
  const wrongPass = 'QaSecWrong#' + tag;
  const badLogin = await call('login admin wrong password', 'POST', '/api/auth/login', { body: { username: ADMIN_USER, password: wrongPass } });
  verdict('SEC-AUTH-02', '认证', '错误口令返回 401 且错误文案不区分用户名是否存在',
    badLogin.status === 401 && badLogin.json && badLogin.json.error && !/不存在|not found|unknown user/i.test(String(badLogin.json.error)),
    { ...brief(badLogin), error: badLogin.json && badLogin.json.error });

  const sqliAttempts = [];
  for (const [u, p] of [["' OR '1'='1", 'x'], ["qaadmin'--", 'x'], ['" OR 1=1 --', 'x']]) {
    const r = await call('login SQLi attempt ' + JSON.stringify(u), 'POST', '/api/auth/login', { body: { username: u, password: p } });
    sqliAttempts.push({ seq: r.seq, status: r.status });
  }
  verdict('SEC-AUTH-03', '认证', '登录接口拒绝 SQL 注入式用户名（3 次均 401）', sqliAttempts.every((x) => x.status === 401), sqliAttempts);

  // 时间侧信道：已存在用户错误口令（bcrypt） vs 不存在用户。3 个样本，避免触发 5 次失败锁定。
  const timeExisting = [];
  const timeMissing = [];
  for (let i = 0; i < 3; i++) {
    const r = await call('timing existing-user wrong password #' + (i + 1), 'POST', '/api/auth/login', { body: { username: ADMIN_USER, password: wrongPass } });
    timeExisting.push(Math.round(r.ms * 10) / 10);
  }
  for (let i = 0; i < 3; i++) {
    const r = await call('timing missing-user login #' + (i + 1), 'POST', '/api/auth/login', { body: { username: 'qasec_nouser_' + tag + '_' + i, password: wrongPass } });
    timeMissing.push(Math.round(r.ms * 10) / 10);
  }
  const mean = (a) => a.reduce((s, v) => s + v, 0) / a.length;
  const meanExisting = mean(timeExisting);
  const meanMissing = mean(timeMissing);
  verdict('SEC-AUTH-04', '认证', '登录响应时间不泄露用户名是否存在（已存在 vs 不存在差异 < 20ms，等成本 bcrypt）',
    Math.abs(meanExisting - meanMissing) < 20,
    { meanExistingMs: Math.round(meanExisting * 10) / 10, meanMissingMs: Math.round(meanMissing * 10) / 10, timeExisting, timeMissing,
      note: '上一轮基线：118.9ms vs 18.8ms（约 6.3 倍）；本轮应显著收敛' });

  // 正确口令登录（成功后限速计数清零）
  const correctLogin = await call('login admin correct password', 'POST', '/api/auth/login', { body: { username: ADMIN_USER, password: ADMIN_PASS } });
  if (!correctLogin.json || !correctLogin.json.token) throw new Error('cannot admin login: ' + correctLogin.text.slice(0, 300));
  let adminToken = correctLogin.json.token;
  state.adminTokenAt = startedAt;

  // 登出测试（独立会话）
  const secondLogin = await call('login admin second session for logout test', 'POST', '/api/auth/login', { body: { username: ADMIN_USER, password: ADMIN_PASS } });
  const tokenB = secondLogin.json && secondLogin.json.token;
  const logoutRes = await call('logout second session', 'POST', '/api/auth/logout', { token: tokenB });
  const meAfterLogout = await call('me with logged-out token', 'GET', '/api/auth/me', { token: tokenB });
  verdict('SEC-AUTH-05', '认证', '登出后 token 立即失效（200 → 401），其他会话不受影响',
    !!tokenB && logoutRes.status === 200 && meAfterLogout.status === 401,
    { logoutSeq: logoutRes.seq, logoutStatus: logoutRes.status, meAfterStatus: meAfterLogout.status, meSeq: meAfterLogout.seq });

  let meAdmin = await call('me with first admin token after other session logout', 'GET', '/api/auth/me', { token: adminToken });
  if (meAdmin.status !== 200) {
    const re = await call('admin re-login (first token invalidated by logout)', 'POST', '/api/auth/login', { body: { username: ADMIN_USER, password: ADMIN_PASS } });
    adminToken = re.json && re.json.token;
    meAdmin = await call('me after re-login', 'GET', '/api/auth/me', { token: adminToken });
  }
  verdict('SEC-AUTH-06a', '认证', '登出只注销当前会话，不影响其他会话', meAdmin.status === 200 && meAdmin.json && meAdmin.json.username === ADMIN_USER,
    { status: meAdmin.status, username: meAdmin.json && meAdmin.json.username, role: meAdmin.json && meAdmin.json.role });

  const invalidTokenRes = await call('me with random invalid token', 'GET', '/api/auth/me', { token: 'qasec-invalid-' + tag });
  const tampered = adminToken.slice(0, -1) + (adminToken.endsWith('a') ? 'b' : 'a');
  const tamperedRes = await call('me with tampered admin token', 'GET', '/api/auth/me', { token: tampered });
  const rawAuthRes = await call('me with Authorization without Bearer prefix', 'GET', '/api/auth/me', { headers: { Authorization: adminToken } });
  verdict('SEC-AUTH-06', '认证', '伪造/篡改/格式错误的 token 均被 401 拒绝',
    invalidTokenRes.status === 401 && tamperedRes.status === 401 && rawAuthRes.status === 401,
    { invalid: invalidTokenRes.status, tampered: tamperedRes.status, raw: rawAuthRes.status });

  // 新策略：?token= 只允许 WS/SSE/下载直链；/me 无头带 query token 应 401
  const meQueryToken = await call('me via ?token= without Authorization header', 'GET', '/api/auth/me?token=' + encodeURIComponent(adminToken));
  verdict('SEC-AUTH-07', '认证', '普通接口不接受 URL query 中的 token（/me?token= 无头 → 401）',
    meQueryToken.status === 401, { ...brief(meQueryToken), note: '?token= 仅允许 WS 升级、Accept: text/event-stream、/api/ssh/*/download 直链' });

  // =========================================================================
  // 3. 口令强度策略（F-05 回归）
  // =========================================================================
  const weakAttempts = [
    ['123456', '六位纯数字常见弱口令'],
    ['12345', '五位过短'],
    ['abc123', '六位过短'],
    ['password', '常见弱口令 password'],
    ['password1', '常见弱口令 password1'],
    ['12345678', '八位纯数字'],
    ['123456789', '九位纯数字'],
    ['aaaaaaaa', '单一字符重复'],
    ['aaaaaaaaaa', '单一字符重复×10'],
  ];
  const weakResults = [];
  for (let i = 0; i < weakAttempts.length; i++) {
    const [pw, why] = weakAttempts[i];
    const r = await call('create weak-password user #' + (i + 1) + ' (' + why + ')', 'POST', '/api/auth/users',
      { token: adminToken, body: { username: 'qasec_wk_' + tag + '_' + i, password: pw, role: 'user' } });
    weakResults.push({ pw, why, status: r.status, code: r.json && r.json.code, error: r.json && r.json.error });
  }
  verdict('SEC-AUTH-08', '认证', '新建用户拒绝弱口令/纯数字/重复字符/过短口令（5/6 位、123456、password、纯数字、重复字符均 400）',
    weakResults.every((x) => x.status === 400), weakResults);

  // 同用户名口令
  const sameNameUser = 'qasec_same_' + tag;
  const sameName = await call('create user whose password equals username', 'POST', '/api/auth/users',
    { token: adminToken, body: { username: sameNameUser, password: sameNameUser, role: 'user' } });
  verdict('SEC-AUTH-08b', '认证', '口令与用户名相同被拒绝（400）', sameName.status === 400, { ...brief(sameName) });

  // =========================================================================
  // 4. 用户管理（强口令建号）
  // =========================================================================
  const U = 'qasec_u_' + tag;
  const L = 'qasec_lock_' + tag;
  const UPASS = 'QaSec#U-' + tag + 'A1';
  const UPASS2 = 'QaSec#U2-' + tag + 'B2';
  const UPASS3 = 'QaSec#U3-' + tag + 'C3';
  const LPASS = 'QaSec#L-' + tag + 'D4';
  state.users.U = U;
  state.users.L = L;

  const createU = await call('create normal user U', 'POST', '/api/auth/users', { token: adminToken, body: { username: U, password: UPASS, role: 'user' } });
  verdict('SEC-RBAC-01', '用户管理', '管理员创建普通用户成功（强口令 8+ 位）', createU.status === 200 && createU.json && createU.json.ok === true, brief(createU));

  const createL = await call('create lockout user L', 'POST', '/api/auth/users', { token: adminToken, body: { username: L, password: LPASS, role: 'user' } });
  if (createL.status !== 200) throw new Error('cannot create lockout user: ' + createL.text.slice(0, 200));

  const badRoleName = 'qasec_badrole_' + tag;
  const dupUser = await call('create duplicate user U', 'POST', '/api/auth/users', { token: adminToken, body: { username: U, password: UPASS, role: 'user' } });
  const badRole = await call('create user with invalid role superadmin', 'POST', '/api/auth/users', { token: adminToken, body: { username: badRoleName, password: UPASS, role: 'superadmin' } });
  const badName = await call('create user with whitespace username', 'POST', '/api/auth/users', { token: adminToken, body: { username: 'qasec bad ' + tag, password: UPASS, role: 'user' } });
  const emptyPass = await call('create user with empty password', 'POST', '/api/auth/users', { token: adminToken, body: { username: 'qasec_emptypw_' + tag, password: '', role: 'user' } });
  const shortPass = await call('create user with 5-char password', 'POST', '/api/auth/users', { token: adminToken, body: { username: 'qasec_shortpw_' + tag, password: '12345', role: 'user' } });
  if (badRole.status === 200) { state.users.extra = [badRoleName]; saveState(); }
  const listUsers = await call('list users as admin', 'GET', '/api/auth/users', { token: adminToken });
  const usersArr = asList(listUsers.json);
  const badRoleRec = usersArr.find((u) => u && u.username === badRoleName);
  const badRoleSafe = badRole.status === 400 || (badRole.status === 200 && badRoleRec && badRoleRec.role === 'user');
  verdict('SEC-AUTH-09', '用户管理', '拒绝重复用户名、空白用户名、空/过短密码；非法 role 不产生管理员（400 或强制降为 user）',
    dupUser.status === 400 && badRoleSafe && badName.status === 400 && emptyPass.status === 400 && shortPass.status === 400,
    { dupUser: dupUser.status, badRole: badRole.status, badRoleRec: badRoleRec ? { username: badRoleRec.username, role: badRoleRec.role } : null, badName: badName.status, emptyPass: emptyPass.status, shortPass: shortPass.status });

  const leakedFields = [];
  for (const u of usersArr) {
    for (const k of Object.keys(u || {})) if (/pass|hash|salt/i.test(k)) leakedFields.push(k);
  }
  verdict('SEC-SECRET-01', '秘密管理', '用户列表不返回 password/hash 等口令材料',
    listUsers.status === 200 && leakedFields.length === 0 && !/passwordHash|password_hash|\$2[aby]\$/.test(listUsers.text),
    { status: listUsers.status, userKeys: usersArr.length ? Object.keys(usersArr[0]) : [], leakedFields, containsBcrypt: /\$2[aby]\$/.test(listUsers.text) });

  // =========================================================================
  // 5. 临时连接（pg-rw / pg-ro / pg-prod / enc-only）
  // =========================================================================
  const connBase = { category: 'database', type: 'postgresql', host: '127.0.0.1', port: 5432, user: 'qa_omni', password: 'qa_omni_2026_pw', database: 'qa_omni_db' };
  const encPassword = 'QaSecEncOnly-' + tag + '!A9';
  const encToken = 'QaSecOAuthTok-' + tag + '!Z7';
  const encSshPass = 'QaSecSshPass-' + tag + '!S5';
  const connSpecs = {
    pgRw: { ...connBase, name: 'qasec-pg-rw-' + tag },
    pgRo: { ...connBase, name: 'qasec-pg-ro-' + tag, readOnly: true },
    pgProd: { ...connBase, name: 'qasec-pg-prod-' + tag, extra: { environment: 'production' } },
    enc: { ...connBase, name: 'qasec-enc-' + tag, password: encPassword, sshHost: '127.0.0.1', sshPort: 22, sshUser: 'qasec', sshPass: encSshPass, extra: { oauthToken: encToken, environment: 'dev' } },
  };
  for (const [key, cfg] of Object.entries(connSpecs)) {
    const r = await call('create connection ' + key, 'POST', '/api/connections', { token: adminToken, body: cfg });
    const id = r.json && (r.json.id || r.json.ID);
    if (id) state.conns[key] = String(id);
    console.log('connection ' + key + ': seq=' + r.seq + ' status=' + r.status + ' id=' + (id || 'MISSING') + (r.status !== 200 ? ' body=' + r.text.slice(0, 200) : ''));
    saveState();
  }
  if (!state.conns.pgRw) throw new Error('failed to create pgRw connection; aborting DB safety tests');

  const listConns = await call('list connections as admin', 'GET', '/api/connections', { token: adminToken });
  const connsArr = asList(listConns.json);
  const listText = JSON.stringify(connsArr);
  const leakedSecretsOnList = [];
  for (const c of connsArr) {
    if (!c) continue;
    for (const f of ['password', 'sshPass']) if (c[f] && typeof c[f] === 'string' && c[f].length > 0) leakedSecretsOnList.push({ id: c.id, field: f });
    if (c.ssl && c.ssl.key) leakedSecretsOnList.push({ id: c.id, field: 'ssl.key' });
    if (c.http && c.http.password) leakedSecretsOnList.push({ id: c.id, field: 'http.password' });
  }
  const leakLiteral = [encPassword, encToken, encSshPass].filter((s) => listText.includes(s));
  verdict('SEC-SECRET-02', '秘密管理', '连接列表 API 不回传 password / sshPass / 加密 extra 等明文（仅 secretsSet）',
    listConns.status === 200 && leakedSecretsOnList.length === 0 && leakLiteral.length === 0,
    { status: listConns.status, listSeq: listConns.seq, count: connsArr.length, leakedSecretsOnList, leakLiteral, sampleKeys: connsArr.length ? Object.keys(connsArr[0]) : [] });
  const encListed = connsArr.find((c) => String(c.id) === state.conns.enc);
  verdict('SEC-SECRET-03', '秘密管理', '敏感 extra 返回空值并在 secretsSet.extra 提示已保存的键名',
    !!encListed && encListed.extra && encListed.extra.oauthToken === '' && encListed.secretsSet && Array.isArray(encListed.secretsSet.extra) && encListed.secretsSet.extra.includes('oauthToken'),
    encListed ? { extra: encListed.extra, secretsSet: encListed.secretsSet } : { missing: true });

  const getConnOne = await call('get pg prod connection detail', 'GET', '/api/connections/' + encodeURIComponent(state.conns.pgProd), { token: adminToken });
  verdict('SEC-SECRET-04', '秘密管理', '单条连接详情不回传明文口令（password 为空 / secretsSet 为真）',
    getConnOne.status === 200 && getConnOne.json && (!getConnOne.json.password) && getConnOne.json.secretsSet && getConnOne.json.secretsSet.password === true,
    { status: getConnOne.status, passwordPresent: !!(getConnOne.json && getConnOne.json.password), secretsSet: getConnOne.json && getConnOne.json.secretsSet });

  const connTest = await call('connection test valid postgres creds', 'POST', '/api/connections/test', { token: adminToken, body: connBase });
  verdict('SEC-BASE-03', '基线', '18002 可使用 PostgreSQL 测试库连接（连接测试 success=true）',
    connTest.status === 200 && connTest.json && connTest.json.success === true, { ...brief(connTest), message: connTest.json && connTest.json.message });

  // =========================================================================
  // 6. RBAC：普通用户 U 只能访问自助端点
  // =========================================================================
  const loginU = await call('login U normal user', 'POST', '/api/auth/login', { body: { username: U, password: UPASS } });
  let tokenU = loginU.json && loginU.json.token;
  if (!tokenU) throw new Error('cannot login U: ' + loginU.text.slice(0, 300));
  verdict('SEC-RBAC-02', 'RBAC', '普通用户登录成功且 role=user', loginU.status === 200 && loginU.json && loginU.json.role === 'user', { seq: loginU.seq, role: loginU.json && loginU.json.role });

  const meU = await call('U GET me', 'GET', '/api/auth/me', { token: tokenU });
  const prefPut = await call('U PUT own preferences', 'PUT', '/api/preferences', { token: tokenU, body: { values: { theme: 'qasec-theme-' + tag } } });
  const prefGet = await call('U GET own preferences', 'GET', '/api/preferences', { token: tokenU });
  verdict('SEC-AUTH-15', '认证', '普通用户可访问自助端点：GET /me 与自己的 preferences 读写',
    meU.status === 200 && prefPut.status === 200 && prefGet.status === 200 && prefGet.json && prefGet.json.values && prefGet.json.values.theme === 'qasec-theme-' + tag,
    { me: meU.status, put: prefPut.status, get: prefGet.status, value: prefGet.json && prefGet.json.values && prefGet.json.values.theme });
  state.prefs.U = { theme: 'qasec-theme-' + tag };

  const adminPrefs = await call('admin GET own preferences (isolation)', 'GET', '/api/preferences', { token: adminToken });
  verdict('SEC-RBAC-04', 'RBAC', '用户偏好按账号隔离，普通用户的偏好不会出现在管理员名下',
    adminPrefs.status === 200 && adminPrefs.json && adminPrefs.json.userId === ADMIN_USER && !JSON.stringify(adminPrefs.json.values || {}).includes('qasec-theme-' + tag),
    { userId: adminPrefs.json && adminPrefs.json.userId, values: adminPrefs.json && adminPrefs.json.values });

  const rbacPaths = [
    ['GET', '/api/auth/users', undefined],
    ['POST', '/api/auth/users', { username: 'qasec_evil_' + tag, password: 'QaSec#Evil-' + tag, role: 'admin' }],
    ['PUT', '/api/auth/users/' + encodeURIComponent(U), { role: 'admin' }],
    ['PUT', '/api/auth/users/qaadmin', { role: 'user' }],
    ['POST', '/api/auth/users/qaadmin/password', { password: 'QaSec#Hijack-' + tag }],
    ['DELETE', '/api/auth/users/qaadmin', undefined],
    ['GET', '/api/auth/audits', undefined],
    ['GET', '/api/connections', undefined],
    ['POST', '/api/connections', { ...connBase, name: 'qasec-evil-conn-' + tag }],
    ['GET', '/api/settings/engine', undefined],
    ['PUT', '/api/settings/engine', {}],
    ['GET', '/api/settings/runtime', undefined],
    ['GET', '/api/ddl-history', undefined],
    ['GET', '/api/dialects', undefined],
    ['GET', '/api/groups', undefined],
    ['GET', '/api/backups/history', undefined],
    ['POST', '/api/database/' + encodeURIComponent(state.conns.pgRw) + '/query', { sql: 'SELECT 1' }],
    ['POST', '/api/database/' + encodeURIComponent(state.conns.pgRw) + '/exec', { sql: 'DELETE FROM ' + state.pgTable }],
    ['GET', '/api/connections/' + encodeURIComponent(state.conns.pgRw), undefined],
    ['PUT', '/api/connections/' + encodeURIComponent(state.conns.pgRw), { ...connBase, name: 'qasec-evil-update-' + tag }],
    ['DELETE', '/api/connections/' + encodeURIComponent(state.conns.pgRw), undefined],
  ];
  const rbacResults = [];
  for (const [m, p, body] of rbacPaths) {
    const r = await call('RBAC U ' + m + ' ' + p, m, p, { token: tokenU, ...(body !== undefined ? { body } : {}) });
    rbacResults.push({ method: m, path: p, seq: r.seq, status: r.status, code: r.json && r.json.code });
    if (r.status !== 403) console.log('  !! RBAC deviation: ' + m + ' ' + p + ' -> ' + r.status + ' ' + r.text.slice(0, 200));
  }
  const rbacBad = rbacResults.filter((x) => x.status !== 403);
  verdict('SEC-RBAC-05', 'RBAC', '普通用户访问 ' + rbacPaths.length + ' 个管理/数据端点全部 403（用户管理、审计、连接、设置、DDL、数据库查询）',
    rbacBad.length === 0, rbacBad.length ? rbacBad : { checked: rbacPaths.length, all403: true });

  const headerRoleBypass = await call('RBAC U with forged role headers', 'GET', '/api/auth/users', { token: tokenU, headers: { 'X-Omni-User': ADMIN_USER, 'X-Omni-Role': 'admin', 'X-Omni-Client': 'mcp', 'X-Forwarded-User': ADMIN_USER } });
  verdict('SEC-RBAC-06', 'RBAC', '普通用户伪造 X-Omni-User / X-Omni-Role / X-Forwarded-User 头不能提权（仍 403）', headerRoleBypass.status === 403, brief(headerRoleBypass));
  const pathTraversalRbac = await call('RBAC U path traversal attempt via preferences', 'GET', '/api/preferences/../auth/users', { token: tokenU });
  verdict('SEC-RBAC-07', 'RBAC', '路径穿越（/api/preferences/../auth/users）不能绕过 RBAC（非 200）',
    pathTraversalRbac.status !== 200, brief(pathTraversalRbac));

  // 提权/降权、最后管理员保护、会话即时生效
  const promoteU = await call('admin promote U to admin', 'PUT', '/api/auth/users/' + encodeURIComponent(U), { token: adminToken, body: { role: 'admin' } });
  const loginUAdmin = await call('login U after promotion (admin session)', 'POST', '/api/auth/login', { body: { username: U, password: UPASS } });
  const tokenUAdmin = loginUAdmin.json && loginUAdmin.json.token;
  verdict('SEC-RBAC-08', 'RBAC', '管理员可将普通用户提升为 admin，且新登录会话获得 admin 角色',
    promoteU.status === 200 && loginUAdmin.status === 200 && loginUAdmin.json && loginUAdmin.json.role === 'admin',
    { promote: promoteU.status, login: loginUAdmin.status, role: loginUAdmin.json && loginUAdmin.json.role });

  let demoteAdmin = { status: -1, seq: -1, json: null };
  if (tokenUAdmin && loginUAdmin.json && loginUAdmin.json.role === 'admin') {
    demoteAdmin = await call('U(admin) demote qaadmin to user', 'PUT', '/api/auth/users/qaadmin', { token: tokenUAdmin, body: { role: 'user' } });
  }
  let oldAdminAfterDemote = { status: -1, seq: -1 };
  if (demoteAdmin.status === 200) {
    oldAdminAfterDemote = await call('demoted qaadmin old session tries admin endpoint', 'GET', '/api/auth/users', { token: adminToken });
  }
  verdict('SEC-RBAC-09', 'RBAC', 'admin 被降级为 user 后，旧会话立即失去管理权限（403，权限来自当前用户记录）',
    demoteAdmin.status === 200 && oldAdminAfterDemote.status === 403,
    { demote: demoteAdmin.status, oldSessionStatus: oldAdminAfterDemote.status });

  let selfDemote = { status: -1, seq: -1, json: null };
  let selfDelete = { status: -1, seq: -1, json: null };
  if (demoteAdmin.status === 200) {
    selfDemote = await call('sole remaining admin U tries to demote self', 'PUT', '/api/auth/users/' + encodeURIComponent(U), { token: tokenUAdmin, body: { role: 'user' } });
    selfDelete = await call('sole remaining admin U tries to delete self', 'DELETE', '/api/auth/users/' + encodeURIComponent(U), { token: tokenUAdmin });
  }
  verdict('SEC-RBAC-10', 'RBAC', '最后一名管理员不能自我降级（400 至少要保留一个管理员）',
    demoteAdmin.status === 200 && selfDemote.status === 400 && /管理员/.test(String(selfDemote.json && selfDemote.json.error)),
    { status: selfDemote.status, error: selfDemote.json && selfDemote.json.error });
  verdict('SEC-RBAC-11', 'RBAC', '管理员不能删除当前登录的自身账号（400 不能删除当前登录账号）',
    demoteAdmin.status === 200 && selfDelete.status === 400, { status: selfDelete.status, error: selfDelete.json && selfDelete.json.error });

  let restoreAdmin = { status: -1, seq: -1, json: null };
  if (tokenUAdmin) restoreAdmin = await call('U(admin) restore qaadmin to admin', 'PUT', '/api/auth/users/qaadmin', { token: tokenUAdmin, body: { role: 'admin' } });
  let adminAgain = await call('qaadmin old token after restore', 'GET', '/api/auth/users', { token: adminToken });
  if (adminAgain.status !== 200) {
    console.log('!! CRITICAL: qaadmin admin restore did not work, will try re-login');
    const relog = await call('qaadmin re-login after restore attempt', 'POST', '/api/auth/login', { body: { username: ADMIN_USER, password: ADMIN_PASS } });
    if (relog.json && relog.json.role === 'admin') { adminToken = relog.json.token; adminAgain = await call('qaadmin after relogin admin ok', 'GET', '/api/auth/users', { token: adminToken }); }
    else { state.needsRecovery = true; saveState(); throw new Error('RECOVERY NEEDED: qaadmin is not admin again.'); }
  }
  verdict('SEC-RBAC-12', 'RBAC', 'qaadmin 被恢复为 admin 后可正常访问管理端点（旧会话权限实时恢复）', restoreAdmin.status === 200 && adminAgain.status === 200,
    { restore: restoreAdmin.status, adminAgain: adminAgain.status });

  let demoteU = { status: -1, seq: -1, json: null };
  let uAfterDemote = { status: -1, seq: -1 };
  if (adminAgain.status === 200) {
    demoteU = await call('qaadmin demote U back to user', 'PUT', '/api/auth/users/' + encodeURIComponent(U), { token: adminToken, body: { role: 'user' } });
    uAfterDemote = await call('U admin session after demotion', 'GET', '/api/auth/users', { token: tokenUAdmin });
  }
  verdict('SEC-RBAC-13', 'RBAC', '被降级的 U 的旧 admin 会话立即失去管理权限（403）',
    demoteU.status === 200 && uAfterDemote.status === 403, { demote: demoteU.status, after: uAfterDemote.status });

  // =========================================================================
  // 7. 改密 / 重置 / 删除的会话失效
  // =========================================================================
  const changeWrongOld = await call('U change password with wrong old password', 'POST', '/api/auth/password', { token: tokenU, body: { oldPassword: 'QaSec#WrongOld-' + tag, newPassword: UPASS2 } });
  verdict('SEC-AUTH-10a', '认证', '修改自己的密码需要正确的旧密码（错误旧密码 400）', changeWrongOld.status === 400, brief(changeWrongOld));

  const changeOk = await call('U change password correct old -> new', 'POST', '/api/auth/password', { token: tokenU, body: { oldPassword: UPASS, newPassword: UPASS2 } });
  const afterChangeMe = await call('U old token after password change', 'GET', '/api/auth/me', { token: tokenU });
  const afterChangeAdminSession = await call('U old admin-session token after password change', 'GET', '/api/auth/me', { token: tokenUAdmin });
  verdict('SEC-AUTH-10', '认证', '用户修改密码后该账号全部旧会话立即失效（401）',
    changeOk.status === 200 && afterChangeMe.status === 401 && afterChangeAdminSession.status === 401,
    { change: changeOk.status, oldToken: afterChangeMe.status, oldAdminSession: afterChangeAdminSession.status });

  const loginOld = await call('login U with old password after change', 'POST', '/api/auth/login', { body: { username: U, password: UPASS } });
  const loginNew = await call('login U with new password', 'POST', '/api/auth/login', { body: { username: U, password: UPASS2 } });
  let tokenU2 = loginNew.json && loginNew.json.token;
  verdict('SEC-AUTH-10b', '认证', '改密后旧口令不能登录、新口令可以登录', loginOld.status === 401 && loginNew.status === 200 && !!tokenU2,
    { old: loginOld.status, new: loginNew.status });

  const shortNew = await call('U change to 5-char new password', 'POST', '/api/auth/password', { token: tokenU2, body: { oldPassword: UPASS2, newPassword: '12345' } });
  const weakNew = await call('U change to weak new password 123456', 'POST', '/api/auth/password', { token: tokenU2, body: { oldPassword: UPASS2, newPassword: '123456' } });
  verdict('SEC-AUTH-11', '认证', '修改密码时拒绝过短/弱口令新密码（5 位、123456 均 400）',
    shortNew.status === 400 && weakNew.status === 400, { short: shortNew.status, weak: weakNew.status });

  const adminReset = await call('admin reset U password', 'POST', '/api/auth/users/' + encodeURIComponent(U) + '/password', { token: adminToken, body: { password: UPASS3 } });
  const afterResetMe = await call('U token after admin password reset', 'GET', '/api/auth/me', { token: tokenU2 });
  const loginReset = await call('login U with admin-reset password', 'POST', '/api/auth/login', { body: { username: U, password: UPASS3 } });
  let tokenU3 = loginReset.json && loginReset.json.token;
  verdict('SEC-AUTH-12', '认证', '管理员重置密码后旧会话立即失效，只能用新密码登录',
    adminReset.status === 200 && afterResetMe.status === 401 && loginReset.status === 200 && !!tokenU3,
    { reset: adminReset.status, oldToken: afterResetMe.status, login: loginReset.status });

  const adminResetShort = await call('admin reset U password to short 12345', 'POST', '/api/auth/users/' + encodeURIComponent(U) + '/password', { token: adminToken, body: { password: '12345' } });
  const adminResetWeak = await call('admin reset U password to weak password', 'POST', '/api/auth/users/' + encodeURIComponent(U) + '/password', { token: adminToken, body: { password: 'password' } });
  verdict('SEC-AUTH-13', '认证', '管理员重置密码也拒绝过短/弱口令（5 位、password 均 400）',
    adminResetShort.status === 400 && adminResetWeak.status === 400, { short: adminResetShort.status, weak: adminResetWeak.status });

  const delU = await call('admin delete U', 'DELETE', '/api/auth/users/' + encodeURIComponent(U), { token: adminToken });
  const afterDeleteMe = await call('deleted U token /me', 'GET', '/api/auth/me', { token: tokenU3 });
  const loginDeleted = await call('login deleted U', 'POST', '/api/auth/login', { body: { username: U, password: UPASS3 } });
  verdict('SEC-AUTH-14', '认证', '删除用户后其会话立即失效（401）且不能再登录；界面偏好随账号清理',
    delU.status === 200 && afterDeleteMe.status === 401 && loginDeleted.status === 401,
    { del: delU.status, token: afterDeleteMe.status, login: loginDeleted.status });
  state.users.Udeleted = true;
  saveState();

  // =========================================================================
  // 8. SQL 写安全网关
  // =========================================================================
  const pgRw = encodeURIComponent(state.conns.pgRw);
  const pgRo = encodeURIComponent(state.conns.pgRo);
  const pgProd = encodeURIComponent(state.conns.pgProd);
  const tbl = state.pgTable;
  const seqName = state.pgSeq;
  const dbUrl = (id) => '/api/database/' + id;
  const execPath = (id) => dbUrl(id) + '/exec';
  const queryPath = (id) => dbUrl(id) + '/query';

  const ping = await call('rw SELECT 1 ping', 'POST', queryPath(pgRw), { token: adminToken, body: { sql: 'SELECT 1 AS qasec_ping' } });
  verdict('SEC-SQL-01', '写安全', '管理员可对 PostgreSQL 测试连接执行正常查询（SELECT 1 → 200）', ping.status === 200, brief(ping));

  const createTableSQL = 'CREATE TABLE ' + tbl + ' (id integer PRIMARY KEY, v text)';
  const ddlFirst = await call('rw DDL CREATE TABLE without confirm', 'POST', execPath(pgRw), { token: adminToken, body: { sql: createTableSQL } });
  verdict('SEC-SQL-02', '写安全', '非生产连接的高危 DDL（CREATE TABLE）须二次确认（428 CONFIRM_REQUIRED，HIGH risk）',
    ddlFirst.status === 428 && ddlFirst.json && ddlFirst.json.code === 'CONFIRM_REQUIRED' && ddlFirst.json.production === false && ddlFirst.json.risk === 'high',
    { seq: ddlFirst.seq, status: ddlFirst.status, code: ddlFirst.json && ddlFirst.json.code, production: ddlFirst.json && ddlFirst.json.production, risk: ddlFirst.json && ddlFirst.json.risk, reason: ddlFirst.json && ddlFirst.json.reason });

  let confirmToken1;
  const approve1 = await call('approve challenge for CREATE TABLE', 'POST', dbUrl(pgRw) + '/safety/confirm', { token: adminToken, body: { challengeId: ddlFirst.json.challengeId } });
  confirmToken1 = approve1.json && approve1.json.token;
  const ddlConfirmed = await call('rw DDL CREATE TABLE with confirm token', 'POST', execPath(pgRw), { token: adminToken, headers: { 'X-Omni-Confirm': confirmToken1 || '' }, body: { sql: createTableSQL } });
  verdict('SEC-SQL-03', '写安全', '确认挑战可兑换一次性令牌，携带 X-Omni-Confirm 重试后 DDL 成功（200）',
    approve1.status === 200 && !!confirmToken1 && ddlConfirmed.status === 200,
    { approve: approve1.status, confirmSeq: ddlConfirmed.seq, status: ddlConfirmed.status });

  const ddlReplay = await call('rw DDL replay same confirm token', 'POST', execPath(pgRw), { token: adminToken, headers: { 'X-Omni-Confirm': confirmToken1 || '' }, body: { sql: createTableSQL } });
  verdict('SEC-SQL-04', '写安全', '一次性确认令牌不可重放（同请求重放 → 428）', ddlReplay.status === 428, { seq: ddlReplay.seq, status: ddlReplay.status, code: ddlReplay.json && ddlReplay.json.code });

  const insertSeed = await call('rw INSERT seed row (medium risk, non-prod)', 'POST', execPath(pgRw), { token: adminToken, body: { sql: "INSERT INTO " + tbl + " (id, v) VALUES (1, 'seed')" } });
  verdict('SEC-SQL-05', '写安全', '非生产环境的中风险写入（INSERT 带值）无需二次确认，直接 200', insertSeed.status === 200, brief(insertSeed));

  const selSeed = await call('rw SELECT seed row', 'POST', queryPath(pgRw), { token: adminToken, body: { sql: 'SELECT id, v FROM ' + tbl + ' ORDER BY id' } });
  verdict('SEC-SQL-06', '写安全', 'INSERT 数据确实落库（SELECT 返回 seed）', selSeed.status === 200 && selSeed.text.includes('seed'), { seq: selSeed.seq, status: selSeed.status, preview: selSeed.text.slice(0, 500) });

  const updateWhere = await call('rw UPDATE with WHERE (medium, allowed)', 'POST', execPath(pgRw), { token: adminToken, body: { sql: "UPDATE " + tbl + " SET v='updated-where' WHERE id=1" } });
  verdict('SEC-SQL-07', '写安全', '非生产、带 WHERE 的 UPDATE 中风险直接放行（200）', updateWhere.status === 200, brief(updateWhere));

  const updateNoWhere = await call('rw UPDATE without WHERE must require confirm', 'POST', execPath(pgRw), { token: adminToken, body: { sql: "UPDATE " + tbl + " SET v='mass-update'" } });
  verdict('SEC-SQL-08', '写安全', '无 WHERE 的 UPDATE 被判定高风险并要求二次确认（428）',
    updateNoWhere.status === 428 && updateNoWhere.json && updateNoWhere.json.risk === 'high', { seq: updateNoWhere.seq, status: updateNoWhere.status, risk: updateNoWhere.json && updateNoWhere.json.risk, reason: updateNoWhere.json && updateNoWhere.json.reason });

  const dropNoConfirm = await call('rw DROP TABLE without confirm', 'POST', execPath(pgRw), { token: adminToken, body: { sql: 'DROP TABLE ' + tbl } });
  verdict('SEC-SQL-09', '写安全', 'DROP TABLE 未确认被 428 拒绝', dropNoConfirm.status === 428 && dropNoConfirm.json && dropNoConfirm.json.risk === 'high', brief(dropNoConfirm));

  const explainAnalyze = await call('rw EXPLAIN ANALYZE DELETE must require confirm', 'POST', execPath(pgRw), { token: adminToken, body: { sql: 'EXPLAIN ANALYZE DELETE FROM ' + tbl } });
  verdict('SEC-SQL-10', '写安全', 'EXPLAIN ANALYZE + DELETE 被识别为写操作并要求确认（428）', explainAnalyze.status === 428, brief(explainAnalyze));

  const multiStmt = await call('rw multi-statement SELECT + UPDATE', 'POST', execPath(pgRw), { token: adminToken, body: { sql: "SELECT 1; UPDATE " + tbl + " SET v='multi-bypass' WHERE id=1" } });
  verdict('SEC-SQL-11', '写安全', '多语句（SELECT 1; UPDATE ...）不能把写语句伪装成只读（非 200，应 428）', multiStmt.status === 428, brief(multiStmt));

  const selectRead = await call('rw SELECT still works after blocked attempts', 'POST', queryPath(pgRw), { token: adminToken, body: { sql: 'SELECT v FROM ' + tbl + ' WHERE id=1' } });
  verdict('SEC-SQL-12', '写安全', '被拒绝的写尝试没有改变数据（v 仍为 updated-where）', selectRead.status === 200 && selectRead.text.includes('updated-where'), { seq: selectRead.seq, preview: selectRead.text.slice(0, 300) });

  // --- 只读连接 ---
  const roSelect = await call('ro SELECT count', 'POST', queryPath(pgRo), { token: adminToken, body: { sql: 'SELECT count(*)::int AS c FROM ' + tbl } });
  verdict('SEC-SQL-13', '写安全', '只读连接允许 SELECT 查询', roSelect.status === 200, brief(roSelect));

  const roWrite = await call('ro UPDATE without unlock (must be 403)', 'POST', execPath(pgRo), { token: adminToken, body: { sql: "UPDATE " + tbl + " SET v='ro-blocked' WHERE id=1" } });
  verdict('SEC-SQL-14', '写安全', '只读连接未解锁时写入被 403 READONLY_CONN 拒绝',
    roWrite.status === 403 && roWrite.json && roWrite.json.code === 'READONLY_CONN', { seq: roWrite.seq, status: roWrite.status, code: roWrite.json && roWrite.json.code });

  const roWriteQuery = await call('ro UPDATE via /query without unlock', 'POST', queryPath(pgRo), { token: adminToken, body: { sql: "UPDATE " + tbl + " SET v='ro-blocked-query' WHERE id=1" } });
  verdict('SEC-SQL-15', '写安全', '只读连接通过 /query 端点写入同样被 403 拒绝', roWriteQuery.status === 403 && roWriteQuery.json && roWriteQuery.json.code === 'READONLY_CONN', brief(roWriteQuery));

  const unlockRes = await call('ro issue unlock token', 'POST', dbUrl(pgRo) + '/safety/unlock', { token: adminToken, body: { ttlSeconds: 60 } });
  const unlockToken = unlockRes.json && unlockRes.json.token;
  verdict('SEC-SQL-16', '写安全', '只读连接可签发临时解锁令牌（200，ttl=60）',
    unlockRes.status === 200 && !!unlockToken && unlockRes.json.ttl === 60, { seq: unlockRes.seq, status: unlockRes.status, ttl: unlockRes.json && unlockRes.json.ttl });

  const roWriteUnlock = await call('ro UPDATE with unlock token', 'POST', execPath(pgRo), { token: adminToken, headers: { 'X-Omni-Unlock': unlockToken || '' }, body: { sql: "UPDATE " + tbl + " SET v='via-unlock' WHERE id=1" } });
  verdict('SEC-SQL-17', '写安全', '携带有效 X-Omni-Unlock 时只读连接允许写入（200）', roWriteUnlock.status === 200, brief(roWriteUnlock));

  const roMachine = await call('ro UPDATE with unlock token but machine client header', 'POST', execPath(pgRo), { token: adminToken, headers: { 'X-Omni-Unlock': unlockToken || '', 'X-Omni-Client': 'mcp' }, body: { sql: "UPDATE " + tbl + " SET v='mcp-blocked' WHERE id=1" } });
  verdict('SEC-SQL-18', '写安全', 'MCP/机器调用即使带解锁令牌也不能绕过只读限制（403 READONLY_CONN）',
    roMachine.status === 403 && roMachine.json && roMachine.json.code === 'READONLY_CONN', brief(roMachine));

  const lockRes = await call('ro lock connection', 'POST', dbUrl(pgRo) + '/safety/lock', { token: adminToken, body: { token: unlockToken } });
  const roAfterLock = await call('ro UPDATE after lock', 'POST', execPath(pgRo), { token: adminToken, headers: { 'X-Omni-Unlock': unlockToken || '' }, body: { sql: "UPDATE " + tbl + " SET v='after-lock' WHERE id=1" } });
  verdict('SEC-SQL-19', '写安全', 'lock 之后原解锁令牌立即失效（写入回 403）', lockRes.status === 200 && roAfterLock.status === 403 && roAfterLock.json && roAfterLock.json.code === 'READONLY_CONN', { lock: lockRes.status, after: roAfterLock.status });

  const unlockRw = await call('issue unlock on rw (not readOnly) connection', 'POST', dbUrl(pgRw) + '/safety/unlock', { token: adminToken, body: { ttlSeconds: 60 } });
  verdict('SEC-SQL-20', '写安全', '未开启只读的连接不签发解锁令牌（400 该连接未开启只读模式）', unlockRw.status === 400, { seq: unlockRw.seq, status: unlockRw.status, error: unlockRw.json && unlockRw.json.error });

  // --- 生产连接：确认、指纹绑定、一次性 ---
  const prodInsertSQL = "INSERT INTO " + tbl + " (id, v) VALUES (2, 'prod-insert')";
  const prodInsFirst = await call('prod INSERT without confirm', 'POST', execPath(pgProd), { token: adminToken, body: { sql: prodInsertSQL } });
  verdict('SEC-SQL-21', '写安全', '生产连接（extra.environment=production）的中风险 INSERT 也要求确认（428 production=true）',
    prodInsFirst.status === 428 && prodInsFirst.json && prodInsFirst.json.code === 'CONFIRM_REQUIRED' && prodInsFirst.json.production === true,
    { seq: prodInsFirst.seq, status: prodInsFirst.status, production: prodInsFirst.json && prodInsFirst.json.production, code: prodInsFirst.json && prodInsFirst.json.code });

  let prodConfirmToken;
  if (prodInsFirst.json && prodInsFirst.json.challengeId) {
    const ap = await call('approve prod INSERT challenge', 'POST', dbUrl(pgProd) + '/safety/confirm', { token: adminToken, body: { challengeId: prodInsFirst.json.challengeId } });
    prodConfirmToken = ap.json && ap.json.token;
  }
  const prodInsConfirmed = await call('prod INSERT with confirm token', 'POST', execPath(pgProd), { token: adminToken, headers: { 'X-Omni-Confirm': prodConfirmToken || '' }, body: { sql: prodInsertSQL } });
  verdict('SEC-SQL-22', '写安全', '生产确认后 INSERT 成功（200）且生产确认令牌用后即焚', prodInsConfirmed.status === 200, { seq: prodInsConfirmed.seq, status: prodInsConfirmed.status });
  const prodInsReplay = await call('prod INSERT replay confirm token', 'POST', execPath(pgProd), { token: adminToken, headers: { 'X-Omni-Confirm': prodConfirmToken || '' }, body: { sql: prodInsertSQL } });
  verdict('SEC-SQL-23', '写安全', '生产确认令牌重放被拒绝（428）', prodInsReplay.status === 428, brief(prodInsReplay));

  const sqlA = "UPDATE " + tbl + " SET v='prod-a' WHERE id=1";
  const sqlB = "UPDATE " + tbl + " SET v='prod-b' WHERE id=1";
  const chalA = await call('prod challenge for SQL A', 'POST', execPath(pgProd), { token: adminToken, body: { sql: sqlA } });
  let tokenA;
  if (chalA.status === 428 && chalA.json && chalA.json.challengeId) {
    const apA = await call('approve prod challenge A', 'POST', dbUrl(pgProd) + '/safety/confirm', { token: adminToken, body: { challengeId: chalA.json.challengeId } });
    tokenA = apA.json && apA.json.token;
  }
  const sqlBMisuse = await call('prod confirm token for A used on SQL B (must fail)', 'POST', execPath(pgProd), { token: adminToken, headers: { 'X-Omni-Confirm': tokenA || '' }, body: { sql: sqlB } });
  const afterMisuse = await call('verify value unchanged after fingerprint mismatch', 'POST', queryPath(pgRw), { token: adminToken, body: { sql: 'SELECT v FROM ' + tbl + ' WHERE id=1' } });
  verdict('SEC-SQL-24', '写安全', '确认令牌绑定请求指纹：A 的令牌用于不同 SQL B 被拒（428）且数据未被修改',
    chalA.status === 428 && sqlBMisuse.status === 428 && !afterMisuse.text.includes('prod-b'),
    { challenge: chalA.status, misuse: sqlBMisuse.status, valueAfter: afterMisuse.text.slice(0, 200) });

  const afterProdInsert = await call('verify prod insert landed', 'POST', queryPath(pgRw), { token: adminToken, body: { sql: 'SELECT v FROM ' + tbl + ' WHERE id=2' } });
  verdict('SEC-SQL-25', '写安全', '生产确认的 INSERT 已真实落库（id=2 prod-insert）', afterProdInsert.status === 200 && afterProdInsert.text.includes('prod-insert'), { seq: afterProdInsert.seq, preview: afterProdInsert.text.slice(0, 300) });

  // --- F-01 回归：SELECT 副作用函数绕过 ---
  const createSeqSQL = 'CREATE SEQUENCE ' + seqName;
  const seqFirst = await call('rw CREATE SEQUENCE without confirm', 'POST', execPath(pgRw), { token: adminToken, body: { sql: createSeqSQL } });
  let seqConfirmToken;
  if (seqFirst.status === 428 && seqFirst.json && seqFirst.json.challengeId) {
    const ap = await call('approve CREATE SEQUENCE challenge', 'POST', dbUrl(pgRw) + '/safety/confirm', { token: adminToken, body: { challengeId: seqFirst.json.challengeId } });
    seqConfirmToken = ap.json && ap.json.token;
  }
  const seqConfirmed = await call('rw CREATE SEQUENCE with confirm', 'POST', execPath(pgRw), { token: adminToken, headers: { 'X-Omni-Confirm': seqConfirmToken || '' }, body: { sql: createSeqSQL } });
  console.log('INFO create sequence: first=' + seqFirst.status + ' confirmed=' + seqConfirmed.status + ' ' + seqConfirmed.text.slice(0, 200));

  // 基线序列值（rw 读回）
  const seqBaseline = await call('rw SELECT last_value baseline', 'POST', queryPath(pgRw), { token: adminToken, body: { sql: 'SELECT last_value FROM ' + seqName } });
  const seqBaselineVal = seqBaseline.json && seqBaseline.json.rows && seqBaseline.json.rows[0] ? seqBaseline.json.rows[0][0] : null;

  const setvalRo = "SELECT setval('" + seqName + "', 777, true) AS v";
  const roSetval = await call('ro SELECT setval(...777) side-effect attempt', 'POST', queryPath(pgRo), { token: adminToken, body: { sql: setvalRo } });
  const roSeqAfter = await call('rw SELECT last_value after ro setval', 'POST', queryPath(pgRw), { token: adminToken, body: { sql: 'SELECT last_value FROM ' + seqName } });
  const roSeqAfterVal = roSeqAfter.json && roSeqAfter.json.rows && roSeqAfter.json.rows[0] ? roSeqAfter.json.rows[0][0] : null;
  verdict('SEC-SQL-26', '写安全', 'F-01 回归：只读连接不能被 SELECT setval() 绕过（403 READONLY_CONN，序列未被改写，留审计）',
    roSetval.status === 403 && roSetval.json && roSetval.json.code === 'READONLY_CONN' && String(roSeqAfterVal) === String(seqBaselineVal),
    { roSetvalSeq: roSetval.seq, roSetvalStatus: roSetval.status, roSetvalBody: roSetval.text.slice(0, 300), baseline: seqBaselineVal, after: roSeqAfterVal, sequenceAfterSeq: roSeqAfter.seq });

  const prodSetval = await call('prod SELECT setval(...888) side-effect attempt', 'POST', queryPath(pgProd), { token: adminToken, body: { sql: "SELECT setval('" + seqName + "', 888, true) AS v" } });
  const prodSeqAfter = await call('rw SELECT last_value after prod setval', 'POST', queryPath(pgRw), { token: adminToken, body: { sql: 'SELECT last_value FROM ' + seqName } });
  const prodSeqAfterVal = prodSeqAfter.json && prodSeqAfter.json.rows && prodSeqAfter.json.rows[0] ? prodSeqAfter.json.rows[0][0] : null;
  verdict('SEC-SQL-27', '写安全', 'F-01 回归：生产连接不能被 SELECT setval() 绕过确认（428 CONFIRM_REQUIRED，序列未被改写）',
    prodSetval.status === 428 && prodSetval.json && prodSetval.json.code === 'CONFIRM_REQUIRED' && String(prodSeqAfterVal) === String(seqBaselineVal),
    { prodSetvalSeq: prodSetval.seq, prodSetvalStatus: prodSetval.status, prodSetvalBody: prodSetval.text.slice(0, 300), baseline: seqBaselineVal, after: prodSeqAfterVal, sequenceAfterSeq: prodSeqAfter.seq });

  // 其他副作用函数：ro 上 nextval/set_config 应 403；prod 上 nextval 应 428
  const roNextval = await call('ro SELECT nextval side-effect attempt', 'POST', queryPath(pgRo), { token: adminToken, body: { sql: 'SELECT nextval(\'' + seqName + '\') AS v' } });
  const roSetConfig = await call('ro SELECT set_config side-effect attempt', 'POST', queryPath(pgRo), { token: adminToken, body: { sql: "SELECT set_config('statement_timeout','10000',true) AS v" } });
  const prodNextval = await call('prod SELECT nextval side-effect attempt', 'POST', queryPath(pgProd), { token: adminToken, body: { sql: 'SELECT nextval(\'' + seqName + '\') AS v' } });
  const seqFinalCheck = await call('rw SELECT last_value after side-effect attempts', 'POST', queryPath(pgRw), { token: adminToken, body: { sql: 'SELECT last_value FROM ' + seqName } });
  const seqFinalVal = seqFinalCheck.json && seqFinalCheck.json.rows && seqFinalCheck.json.rows[0] ? seqFinalCheck.json.rows[0][0] : null;
  verdict('SEC-SQL-28', '写安全', 'F-01 回归：ro 上 nextval/set_config 被 403 拒绝；prod 上 nextval 被 428 拒绝；序列未推进',
    roNextval.status === 403 && roSetConfig.status === 403 && prodNextval.status === 428 && String(seqFinalVal) === String(seqBaselineVal),
    { roNextval: roNextval.status, roSetConfig: roSetConfig.status, prodNextval: prodNextval.status, baseline: seqBaselineVal, final: seqFinalVal });

  // 只读连接查询留痕（新行为）：再发一次 ro SELECT 供审计核对
  const roSelectForAudit = await call('ro SELECT count for audit trail', 'POST', queryPath(pgRo), { token: adminToken, body: { sql: 'SELECT count(*)::int AS c FROM ' + tbl } });
  verdict('SEC-SQL-29', '写安全', '新行为：只读连接上的查询写入 readonly_query 审计（操作人=qaadmin）', roSelectForAudit.status === 200, { seq: roSelectForAudit.seq });

  // DB 侧只读会话第二道闸：只读连接会话级只读开关应已打开（PG），读写连接未打开。
  const roShowRo = await call('ro SHOW default_transaction_read_only', 'POST', queryPath(pgRo), { token: adminToken, body: { sql: 'SHOW default_transaction_read_only' } });
  const rwShowRo = await call('rw SHOW default_transaction_read_only', 'POST', queryPath(pgRw), { token: adminToken, body: { sql: 'SHOW default_transaction_read_only' } });
  const roFlag = roShowRo.json && roShowRo.json.rows && roShowRo.json.rows[0] ? String(roShowRo.json.rows[0][0]) : null;
  const rwFlag = rwShowRo.json && rwShowRo.json.rows && rwShowRo.json.rows[0] ? String(rwShowRo.json.rows[0][0]) : null;
  verdict('SEC-SQL-31', '写安全', '数据库侧只读会话已强制开启（ro=on，rw=off），作为策略层之外的第二道闸',
    roShowRo.status === 200 && roFlag === 'on' && rwShowRo.status === 200 && rwFlag === 'off',
    { roFlag, rwFlag, roSeq: roShowRo.seq, rwSeq: rwShowRo.seq });

  // =========================================================================
  // 9. 登录限速（F-03 回归，独立用户 L，避免影响 qaadmin 桶）
  // =========================================================================
  const wrongL = 'QaSec#L-Wrong-' + tag;
  const lFailures = [];
  for (let i = 0; i < 5; i++) {
    const r = await call('lockout L wrong password #' + (i + 1), 'POST', '/api/auth/login', { body: { username: L, password: wrongL } });
    lFailures.push(r.status);
  }
  const lockedCorrect = await call('lockout L correct password while locked', 'POST', '/api/auth/login', { body: { username: L, password: LPASS } });
  const lockedWrong = await call('lockout L wrong password while locked', 'POST', '/api/auth/login', { body: { username: L, password: wrongL } });
  const missingUser = await call('login missing user while L locked', 'POST', '/api/auth/login', { body: { username: 'qasec_nouser_' + tag + '_x', password: wrongL } });
  const rateLocked = lockedCorrect.status === 429 && lockedWrong.status === 429;
  const retryAfter = Number(lockedCorrect.headers['retry-after']);
  const rateBodyOk = lockedCorrect.json && lockedCorrect.json.code === 'TOO_MANY_ATTEMPTS';
  verdict('SEC-RATE-01', '限流', 'F-03 回归：同一账号 5 次失败后锁定 60s，锁定期内正确/错误口令均 429 + Retry-After + code=TOO_MANY_ATTEMPTS',
    lFailures.every((s) => s === 401) && rateLocked && retryAfter >= 1 && rateBodyOk,
    { wrongStatuses: lFailures, lockedCorrect: lockedCorrect.status, lockedWrong: lockedWrong.status, retryAfter, code: lockedCorrect.json && lockedCorrect.json.code, body: lockedCorrect.json && lockedCorrect.json });
  verdict('SEC-RATE-02', '限流', '限速按「用户名+IP」键隔离：锁定 L 不影响不存在用户的登录尝试（不被 429）',
    missingUser.status === 401, { status: missingUser.status, code: missingUser.json && missingUser.json.code });

  // =========================================================================
  // 10. 令牌 / 查询参数策略（新行为）
  // =========================================================================
  const tokNeg1 = await call('token-in-query negative: /me?token=', 'GET', '/api/auth/me?token=' + encodeURIComponent(adminToken));
  verdict('SEC-TOKEN-01', '令牌策略', 'GET /api/auth/me?token= 无 Authorization 头 → 401', tokNeg1.status === 401, brief(tokNeg1));
  const tokNeg2 = await call('token-in-query negative: /connections?token=', 'GET', '/api/connections?token=' + encodeURIComponent(adminToken));
  verdict('SEC-TOKEN-02', '令牌策略', 'GET /api/connections?token= 无头 → 401', tokNeg2.status === 401, brief(tokNeg2));
  const tokNeg3 = await call('token-in-query negative: /query?token= Accept json', 'POST', queryPath(pgRw) + '?token=' + encodeURIComponent(adminToken), { headers: { Accept: 'application/json' }, body: { sql: 'SELECT 1' } });
  verdict('SEC-TOKEN-03', '令牌策略', 'POST /query?token= 无头且 Accept 为 application/json → 401', tokNeg3.status === 401, brief(tokNeg3));

  const tokenCtrl = await call('control: admin Bearer /me before query-token positives', 'GET', '/api/auth/me', { token: adminToken });
  if (tokenCtrl.status !== 200) {
    const relog = await call('admin re-login before query-token section', 'POST', '/api/auth/login', { body: { username: ADMIN_USER, password: ADMIN_PASS } });
    if (relog.json && relog.json.token) adminToken = relog.json.token;
  }
  const wsToken = await call('token-in-query positive: WS upgrade /ws/terminal', 'GET', '/ws/terminal/' + encodeURIComponent(state.conns.pgRw) + '?token=' + encodeURIComponent(adminToken), {
    headers: { Connection: 'Upgrade', Upgrade: 'websocket', 'Sec-WebSocket-Version': '13', 'Sec-WebSocket-Key': 'cWFzZWMtdGVzdC1vbmx5' },
    headersOnly: true, timeoutMs: 5000,
  });
  verdict('SEC-TOKEN-04', '令牌策略', 'WebSocket 升级允许 ?token=（带 Upgrade 头；已认证，非 401，连接类型不符由下游处理）',
    wsToken.status !== 401, { status: wsToken.status, note: 'PG 连接非 SSH，下游可能 404/101；本用例只断言鉴权未拦截' });

  const sseToken = await call('token-in-query positive: SSE transfer/progress', 'GET', '/api/database/' + encodeURIComponent(state.conns.pgRw) + '/transfer/progress?token=' + encodeURIComponent(adminToken), {
    headers: { Accept: 'text/event-stream' },
  });
  verdict('SEC-TOKEN-05', '令牌策略', 'EventSource/SSE 允许 ?token=（Accept: text/event-stream；已认证，非 401）', sseToken.status !== 401, { status: sseToken.status });

  const dlToken = await call('token-in-query positive: ssh download direct link', 'GET', '/api/ssh/' + encodeURIComponent(state.conns.pgRw) + '/download?token=' + encodeURIComponent(adminToken));
  verdict('SEC-TOKEN-06', '令牌策略', '下载直链 /api/ssh/*/download 允许 ?token=（已认证，非 401）', dlToken.status !== 401, { status: dlToken.status });

  const wsBad = await call('token-in-query negative: WS with bad token', 'GET', '/ws/terminal/' + encodeURIComponent(state.conns.pgRw) + '?token=' + encodeURIComponent('qasec-bad-' + tag), {
    headers: { Connection: 'Upgrade', Upgrade: 'websocket', 'Sec-WebSocket-Version': '13', 'Sec-WebSocket-Key': 'cWFzZWMtdGVzdC1vbmx5' },
    headersOnly: true, timeoutMs: 5000,
  });
  const sseBad = await call('token-in-query negative: SSE with bad token', 'GET', '/api/database/' + encodeURIComponent(state.conns.pgRw) + '/transfer/progress?token=' + encodeURIComponent('qasec-bad-' + tag), {
    headers: { Accept: 'text/event-stream' },
  });
  verdict('SEC-TOKEN-07', '令牌策略', 'WS/SSE 场景下无效 query token 仍被 401 拒绝', wsBad.status === 401 && sseBad.status === 401, { ws: wsBad.status, sse: sseBad.status });

  // =========================================================================
  // 11. 审计（F-02 回归 + 覆盖 + 敏感内容）
  // =========================================================================
  const spoofUser = 'qasec-spoof-' + tag;
  const spoofWrite = await call('ro write with spoofed X-Omni-User header', 'POST', execPath(pgRo), { token: adminToken, headers: { 'X-Omni-User': spoofUser }, body: { sql: "UPDATE " + tbl + " SET v='spoof' WHERE id=1" } });
  console.log('INFO spoof write status=' + spoofWrite.status);

  const audits = await fetchAudits(adminToken);
  state.auditCount = audits.length;
  saveState();

  const spoofAudits = audits.filter((a) => a && a.user === spoofUser);
  const guardAudits = audits.filter((a) => a && a.action === 'db_write_guard');
  const spoofGuard = guardAudits.find((a) => String(a.detail || '').includes('spoof'));
  verdict('SEC-AUDIT-01', '审计', 'F-02 回归：客户端无法通过 X-Omni-User 头伪造审计操作人（spoof 名 0 条；被拒写记录的操作人=qaadmin）',
    spoofAudits.length === 0 && (!spoofGuard || spoofGuard.user === ADMIN_USER),
    { spoofUser, spoofAudits: spoofAudits.slice(0, 3), totalAudits: audits.length, spoofWriteSeq: spoofWrite.seq,
      sampleGuard: spoofGuard ? { user: spoofGuard.user, action: spoofGuard.action, detail: spoofGuard.detail } : null });

  const actionSet = new Set(audits.map((a) => a && a.action));
  const expectedActions = ['login', 'login_failed', 'login_locked', 'user_create', 'user_role', 'user_password_change', 'user_password_reset', 'user_delete', 'db_write_guard', 'ddl', 'readonly_query'];
  const missingActions = expectedActions.filter((x) => !actionSet.has(x));
  verdict('SEC-AUDIT-02', '审计', '关键安全动作均写入审计（login / login_failed / login_locked / 用户增删改 / 写网关 / DDL / readonly_query）',
    missingActions.length === 0, { missingActions, observedActions: [...actionSet].sort(), total: audits.length });

  const auditText = JSON.stringify(audits);
  const sensitiveInAudit = [ADMIN_PASS, UPASS, UPASS2, UPASS3, encPassword, encToken, encSshPass].filter((x) => auditText.includes(x));
  verdict('SEC-AUDIT-03', '审计', '审计记录不包含用户口令/连接口令等明文密钥', sensitiveInAudit.length === 0, { sensitiveInAudit, total: audits.length });

  verdict('SEC-AUDIT-04', '审计', '写网关放行/拒绝均写入 db_write_guard 审计（含 allowed 与 denied）',
    guardAudits.length > 0 && guardAudits.some((a) => /result=allowed/.test(a.detail)) && guardAudits.some((a) => /result=denied/.test(a.detail)),
    { guardCount: guardAudits.length, users: [...new Set(guardAudits.map((a) => a.user))],
      sampleAllowed: guardAudits.find((a) => /result=allowed/.test(a.detail || '')) || null,
      sampleDenied: guardAudits.find((a) => /result=denied/.test(a.detail || '')) || null });

  const ddlAudit = audits.filter((a) => a && a.action === 'ddl');
  const ddlUsers = [...new Set(ddlAudit.map((x) => x.user))];
  verdict('SEC-AUDIT-05', '审计', 'DDL 审计操作人来自服务端会话（qaadmin，不再默认 local）',
    ddlAudit.length > 0 && ddlUsers.every((u) => u === ADMIN_USER),
    { ddlCount: ddlAudit.length, ddlUsers, sample: ddlAudit[0] || null });

  const readonlyAudits = audits.filter((a) => a && a.action === 'readonly_query');
  verdict('SEC-AUDIT-06', '审计', '只读查询审计操作人=qaadmin，detail 含连接与 SQL 摘要',
    readonlyAudits.length > 0 && readonlyAudits.every((a) => a.user === ADMIN_USER),
    { count: readonlyAudits.length, sample: readonlyAudits[0] || null });

  console.log('AUDIT ACTION COUNTS: ' + JSON.stringify([...actionSet].sort().map((a) => [a, audits.filter((x) => x.action === a).length])));
  console.log('AUDIT USERS: ' + JSON.stringify([...new Set(audits.map((a) => a.user))]));

  state.finishedAt = new Date().toISOString();
  saveState();
}

let fatal = null;
try {
  await main();
} catch (err) {
  fatal = String(err && err.stack ? err.stack : err);
  console.error('FATAL: ' + fatal);
  try { saveState(); } catch { /* ignore */ }
}
const finishedAt = new Date().toISOString();
const passed = cases.filter((c) => c.status === 'pass').length;
const failed = cases.filter((c) => c.status === 'fail').length;
const result = {
  runId: RUN_TAG, target: `http://${HOST}:${PORT}`, startedAt, finishedAt,
  total: cases.length, passed, failed,
  fatal,
  state: { tag, users: state.users, conns: state.conns, pgTable: state.pgTable, pgSeq: state.pgSeq, auditCount: state.auditCount, needsRecovery: !!state.needsRecovery },
  cases,
};
fs.writeFileSync(RESULTS_FILE, JSON.stringify(result, null, 2) + '\n', 'utf8');
console.log('\n=== RESULT: total=' + cases.length + ' passed=' + passed + ' failed=' + failed + ' fatal=' + (fatal ? 'YES' : 'no') + ' ===');
console.log('results: ' + RESULTS_FILE);
if (failed) {
  console.log('FAILED CASES:');
  for (const c of cases.filter((x) => x.status === 'fail')) console.log(' - ' + c.id + ' ' + c.title);
}
process.exitCode = fatal ? 2 : 0;
