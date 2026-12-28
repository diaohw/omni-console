#!/usr/bin/env node
/**
 * Security-cluster cleanup for the isolated 18002 cluster acceptance instance.
 *
 * Reads docs/qa/acceptance-2026-12-24/security/raw/security-state.json (written by
 * run-security-tests.mjs), then removes only the artifacts that run created:
 *   - PG objects: qasec_tbl_<tag>, qasec_seq_<tag> (via the confirmed /exec flow)
 *   - connections: state.conns.{pgRw,pgRo,pgProd,enc}
 *   - users: state.users.W, state.users.extra, state.users.U (if still present)
 * Never touches 18000/18001; only http://localhost:18002.
 */
import fs from 'node:fs';
import path from 'node:path';

const BASE = process.env.OMNI_QA_CLUSTER_BASE || 'http://localhost:18002';
const ADMIN_USER = 'qaadmin';
const ADMIN_PASS = 'QaAdmin#2026!Strong';
const ROOT = process.cwd();
const RAW = path.join(ROOT, 'docs', 'qa', 'acceptance-2026-12-24', 'security', 'raw');
const STATE_PATH = path.join(RAW, 'security-state.json');
const EVIDENCE_PATH = path.join(RAW, 'http-cleanup.jsonl');
const RESULT_PATH = path.join(RAW, 'cleanup-results.json');

if (!fs.existsSync(STATE_PATH)) {
  console.error('state file missing:', STATE_PATH);
  process.exit(2);
}
const state = JSON.parse(fs.readFileSync(STATE_PATH, 'utf8'));
fs.writeFileSync(EVIDENCE_PATH, '');
let seq = 0;
const evidence = [];

function redact(obj) {
  if (!obj || typeof obj !== 'object') return obj;
  const out = Array.isArray(obj) ? [] : {};
  for (const [k, v] of Object.entries(obj)) {
    if (/^(password|newPassword|oldPassword|sshPass|token|confirmToken)$/i.test(k)) out[k] = '***REDACTED***';
    else out[k] = v;
  }
  return out;
}

async function call(name, method, urlPath, opts = {}) {
  seq += 1;
  const headers = { Accept: 'application/json', ...(opts.headers || {}) };
  if (opts.token) headers.Authorization = 'Bearer ' + opts.token;
  let body;
  if (opts.body !== undefined) {
    headers['Content-Type'] = 'application/json';
    body = JSON.stringify(opts.body);
  }
  const res = await fetch(BASE + urlPath, { method, headers, body });
  const text = await res.text();
  let json = null;
  try { json = JSON.parse(text); } catch { /* non-json */ }
  const rec = {
    seq, time: new Date().toISOString(), name, method, path: urlPath, status: res.status,
    reqBody: opts.body !== undefined ? redact(opts.body) : undefined,
    reqHeaders: opts.headers ? redact(opts.headers) : undefined,
    responsePreview: text.length > 1500 ? text.slice(0, 1500) + '…' : text,
  };
  evidence.push(rec);
  fs.appendFileSync(EVIDENCE_PATH, JSON.stringify(rec) + '\n');
  return { status: res.status, json, text };
}

function unwrapList(json) {
  if (Array.isArray(json)) return json;
  if (json && typeof json === 'object') {
    for (const k of ['connections', 'users', 'items', 'data', 'audits']) if (Array.isArray(json[k])) return json[k];
  }
  return [];
}

const steps = [];
const summary = { at: new Date().toISOString(), base: BASE, steps, ok: false };

async function main() {
  const login = await call('admin login for cleanup', 'POST', '/api/auth/login', { body: { username: ADMIN_USER, password: ADMIN_PASS } });
  if (login.status !== 200 || !login.json?.token) throw new Error('admin login failed: ' + login.status);
  const token = login.json.token;

  // --- 1. PG test objects -------------------------------------------------
  const pg = state.conns && state.conns.pgRw;
  if (pg) {
    async function confirmedExec(sql, label) {
      let r = await call(label + ' (no confirm)', 'POST', `/api/database/${pg}/exec`, { token, body: { sql } });
      let rounds = 0;
      while (r.status === 428 && r.json && r.json.challengeId && rounds < 2) {
        rounds += 1;
        const ch = await call(label + ' confirm challenge', 'POST', `/api/database/${pg}/safety/confirm`, { token, body: { challengeId: r.json.challengeId } });
        const confirmToken = ch.json?.token;
        if (!confirmToken) break;
        r = await call(label + ' with confirm token', 'POST', `/api/database/${pg}/exec`, { token, headers: { 'X-Omni-Confirm': confirmToken }, body: { sql } });
      }
      return r;
    }
    const dropTable = await confirmedExec(`DROP TABLE IF EXISTS ${state.pgTable}`, 'drop test table');
    steps.push({ step: 'drop-table', sql: `DROP TABLE IF EXISTS ${state.pgTable}`, status: dropTable.status, ok: dropTable.status === 200, body: dropTable.json ?? dropTable.text.slice(0, 300) });
    const dropSeq = await confirmedExec(`DROP SEQUENCE IF EXISTS ${state.pgSeq}`, 'drop test sequence');
    steps.push({ step: 'drop-sequence', sql: `DROP SEQUENCE IF EXISTS ${state.pgSeq}`, status: dropSeq.status, ok: dropSeq.status === 200, body: dropSeq.json ?? dropSeq.text.slice(0, 300) });
    const verify = await call('verify pg objects dropped', 'POST', `/api/database/${pg}/query`, { token, body: { sql: `SELECT to_regclass('${state.pgTable}') AS tbl, to_regclass('${state.pgSeq}') AS seq` } });
    const row = verify.json?.rows?.[0] ?? [];
    steps.push({ step: 'verify-pg-objects', status: verify.status, ok: verify.status === 200 && row[0] === null && row[1] === null, rows: verify.json?.rows });
  } else {
    steps.push({ step: 'drop-pg-objects', skipped: true, reason: 'no state.conns.pgRw' });
  }

  // --- 2. connections ------------------------------------------------------
  const ids = Object.values(state.conns || {});
  for (const [label, id] of Object.entries(state.conns || {})) {
    const r = await call('delete connection ' + label, 'DELETE', `/api/connections/${encodeURIComponent(id)}`, { token });
    steps.push({ step: 'delete-connection:' + label, id, status: r.status, ok: r.status === 200 });
  }
  if (ids.length) {
    const list = await call('list connections after cleanup', 'GET', '/api/connections', { token });
    const remaining = unwrapList(list.json).filter((c) => ids.includes(String(c.id)));
    steps.push({ step: 'verify-connections', status: list.status, ok: remaining.length === 0, remaining: remaining.map((c) => ({ id: c.id, name: c.name })) });
  }

  // --- 3. users ------------------------------------------------------------
  const userNames = [state.users?.W, ...(state.users?.extra || []), state.users?.U].filter(Boolean);
  for (const name of [...new Set(userNames)]) {
    const r = await call('delete user ' + name, 'DELETE', `/api/auth/users/${encodeURIComponent(name)}`, { token });
    steps.push({ step: 'delete-user:' + name, username: name, status: r.status, ok: r.status === 200 || (name === state.users?.U && (r.status === 400 || r.status === 404)) });
  }
  const ul = await call('list users after cleanup', 'GET', '/api/auth/users', { token });
  const uarr = unwrapList(ul.json);
  const leftovers = uarr.filter((u) => u && (u.username === state.users?.W || (state.users?.extra || []).includes(u.username) || u.username === state.users?.U));
  steps.push({ step: 'verify-users', status: ul.status, ok: leftovers.length === 0, leftoverUsernames: leftovers.map((u) => u.username), allUsernames: uarr.map((u) => u.username) });

  // --- 4. final audit count ------------------------------------------------
  const au = await call('list audits after cleanup', 'GET', '/api/auth/audits', { token });
  const audits = unwrapList(au.json);
  summary.auditCountAfterCleanup = audits.length;

  summary.ok = steps.every((s) => s.skipped || s.ok !== false);
  summary.finishedAt = new Date().toISOString();
}

main()
  .catch((err) => {
    summary.error = String(err && err.stack ? err.stack : err);
    process.exitCode = 1;
  })
  .finally(() => {
    fs.writeFileSync(RESULT_PATH, JSON.stringify(summary, null, 2));
    state.cleanup = { at: summary.finishedAt || new Date().toISOString(), ok: summary.ok, resultPath: RESULT_PATH, evidencePath: EVIDENCE_PATH };
    fs.writeFileSync(STATE_PATH, JSON.stringify(state, null, 2));
    console.log(JSON.stringify(summary, null, 2));
  });
