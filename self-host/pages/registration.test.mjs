// Run from the pages directory with Miniflare installed. Uses local D1 only.
import * as miniflare from 'miniflare';
import { readFile } from 'node:fs/promises';
import { randomBytes, createHash } from 'node:crypto';
import assert from 'node:assert/strict';

function host() {
  const key = randomBytes(32);
  return { id: createHash('sha256').update(key).digest('hex'),
    token: 'Bearer ' + key.toString('base64url'), round: randomBytes(16).toString('hex') };
}

const script = await readFile('public/_worker.js', 'utf8');
const schema = await readFile('schema.sql', 'utf8');
const reserved = host(), fresh = host(), other = host();
const data = randomBytes(48), answer = randomBytes(96);
for (const enabled of [false, true]) {
  const bindings = { HOST_IDS: reserved.id };
  if (enabled) bindings.AUTO_REGISTER = '1';
  const options = { workers: [{
    name: 'signal', modules: true, script, compatibilityDate: '2025-10-01',
    d1Databases: ['SIGNAL'], bindings
  }] };
  const mf = new miniflare.Miniflare(miniflare.convertV4MiniflareOptions?.(options) ?? options);
  try {
    const db = await mf.getD1Database('SIGNAL');
    await db.prepare(schema).run();
    async function call(h, method, part, status, options = {}) {
      const headers = { 'X-LinkDesk-Round': h.round, 'CF-Connecting-IP': '192.0.2.1' };
      if (options.owner) headers.Authorization = options.owner.token;
      if (options.wait) headers.Prefer = 'wait=8';
      const url = 'http://localhost/linkdesk/direct/v1/fixed/' + h.id + '/' + part;
      const res = await mf.dispatchFetch(url, { method, headers, body: options.body });
      assert.equal(res.status, status, method + ' ' + part + ' expected ' + status + ', got ' + res.status);
      if (status === 200 && part === 'offer') assert.equal(res.headers.get('X-LinkDesk-Round'), h.round);
      return Buffer.from(await res.arrayBuffer());
    }
    const put = (h, status) => call(h, 'PUT', 'offer', status, { owner: h, body: data });
    await put(reserved, 201);
    if (!enabled) {
      await put(fresh, 404);
      console.log('Private mode: unlisted denied, reserved accepted');
      continue;
    }
    await call(fresh, 'PUT', 'offer', 403, { body: data });
    await call(fresh, 'PUT', 'offer', 400, { owner: fresh, body: randomBytes(12065) });
    await call(fresh, 'PUT', 'offer', 400, { owner: fresh, body: randomBytes(28) });
    await call(fresh, 'GET', 'offer', 404);
    await put(fresh, 201);
    await call(fresh, 'PUT', 'offer', 403, { owner: other, body: data });
    await call(fresh, 'DELETE', 'offer', 403, { owner: other });
    assert.deepEqual(await call(fresh, 'GET', 'offer', 200), data);
    const poll = call(fresh, 'GET', 'answer', 200, { owner: fresh, wait: true });
    await new Promise(resolve => setTimeout(resolve, 1900));
    await call(fresh, 'PUT', 'answer', 201, { body: answer });
    assert.deepEqual(await poll, answer);
    await put(fresh, 201);
    await call(fresh, 'GET', 'answer', 403, { owner: other });
    assert.deepEqual(await call(fresh, 'GET', 'answer', 200, { owner: fresh }), answer);
    await call(fresh, 'PUT', 'answer', 409, { body: answer });
    const next = { ...fresh, round: other.round };
    await put(next, 201);
    await call(fresh, 'PUT', 'answer', 409, { body: answer });
    await call(fresh, 'DELETE', 'offer', 409, { owner: fresh });
    await call(next, 'DELETE', 'offer', 204, { owner: next });
    await call(next, 'GET', 'offer', 404);
    console.log('Auto mode: owner checks, limits, long poll, replay and revocation passed');
    await db.prepare('DELETE FROM invitations').run();
    await db.prepare(`WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<63)
      INSERT INTO invitations (id,round,offer,expires) SELECT x, 'test', ?, ? FROM n`)
      .bind(data, Date.now() + 60000).run();
    await put(fresh, 201);
    await put(other, 429);
    await put(next, 201);
    await put(reserved, 201);
    await db.prepare("UPDATE invitations SET expires=0 WHERE round='test'").run();
    await put(other, 201);
    assert.equal(await db.prepare('SELECT COUNT(*) AS n FROM invitations').first('n'), 3);
    for (let i = 0; i < 14; i++) await put(host(), 201);
    await put(host(), 429);
    await put(next, 201);
    console.log('Capacity, expiry, per-source throttling and existing host rotation passed');
  } finally {
    await mf.dispose();
  }
}
