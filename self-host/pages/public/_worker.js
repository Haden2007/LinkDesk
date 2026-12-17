const pathPattern = /^\/linkdesk\/direct\/v1\/fixed\/([a-f0-9]{64})\/(offer|answer)$/;
const lifetimeMs = 20000;
const maxBody = 12064;
const maxActive = 64;
// Best-effort per edge instance. The transactional database limit below
// also applies across instances. Never persist client IPs.
const sources = new Map();

function admitSource(request, id, now) {
  const ip = request.headers.get('CF-Connecting-IP');
  if (!ip) return true;
  let bucket = sources.get(ip);
  if (!bucket || bucket.until <= now) {
    if (sources.size >= 1024) sources.delete(sources.keys().next().value);
    bucket = { until: now + 60000, ids: new Set() };
    sources.set(ip, bucket);
  }
  if (bucket.ids.size >= 16 && !bucket.ids.has(id)) return false;
  bucket.ids.add(id);
  return true;
}

function reply(status, body = null, round = null) {
  const headers = new Headers({ 'Cache-Control': 'no-store' });
  if (round) headers.set('X-LinkDesk-Round', round);
  if (body !== null) headers.set('Content-Type', 'application/octet-stream');
  return new Response(body, { status, headers });
}

async function ownsMailbox(header, id) {
  if (!/^Bearer [A-Za-z0-9_-]{43}$/.test(header)) return false;
  const raw = atob(header.slice(7).replaceAll('-', '+').replaceAll('_', '/') + '=');
  const digest = await crypto.subtle.digest('SHA-256', Uint8Array.from(raw, c => c.charCodeAt(0)));
  return Array.from(new Uint8Array(digest), b => b.toString(16).padStart(2, '0')).join('') === id;
}

async function readPayload(request) {
  if (!request.body || Number(request.headers.get('Content-Length')) > maxBody) return null;
  const reader = request.body.getReader();
  const body = new Uint8Array(maxBody);
  let size = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    if (size + value.length > maxBody) {
      await reader.cancel();
      return null;
    }
    body.set(value, size);
    size += value.length;
  }
  return size >= 29 ? body.slice(0, size).buffer : null;
}

export default {
  async fetch(request, env) {
    const path = new URL(request.url).pathname;
    if (path === '/healthz' && request.method === 'GET') return reply(204);
    const match = pathPattern.exec(path);
    if (!match) return reply(404);
    const [, id, part] = match;
    const reserved = (env.HOST_IDS || '').split(/\s+/).includes(id);
    if (!reserved && env.AUTO_REGISTER !== '1') return reply(404);
    const method = request.method;
    if (!['GET', 'PUT'].includes(method) && !(method === 'DELETE' && part === 'offer')) return reply(405);
    if ((part === 'offer' && method !== 'GET') || (part === 'answer' && method === 'GET')) {
      if (!await ownsMailbox(request.headers.get('Authorization') || '', id)) return reply(403);
    }
    const round = request.headers.get('X-LinkDesk-Round') || '';
    if (!(method === 'GET' && part === 'offer') && !/^[a-f0-9]{32}$/i.test(round)) return reply(400);
    const db = env.SIGNAL;
    const payload = method === 'PUT' ? await readPayload(request) : null;
    if (method === 'PUT' && !payload) return reply(400);
    const now = Date.now();
    if (method === 'PUT') {
      if (part === 'offer') {
        if (!reserved && !admitSource(request, id, now)) return reply(429);
        // Register on the first owner-authenticated offer. Replays of the
        // same round must not discard an answer, even at full capacity.
        const [, , check] = await db.batch([
          db.prepare('DELETE FROM invitations WHERE expires<=?').bind(now),
          db.prepare(`INSERT INTO invitations (id, round, offer, expires)
            SELECT ?, ?, ?, ?
            WHERE ? OR EXISTS(SELECT 1 FROM invitations WHERE id=?)
              OR (SELECT COUNT(*) FROM invitations) < ?
            ON CONFLICT (id) DO UPDATE SET round=excluded.round, offer=excluded.offer,
              answer=NULL, expires=excluded.expires WHERE invitations.round<>excluded.round`)
            .bind(id, round, payload, now + lifetimeMs, reserved ? 1 : 0, id, maxActive),
          db.prepare('SELECT 1 FROM invitations WHERE id=? AND round=?').bind(id, round)
        ]);
        return reply(check.results.length ? 201 : 429);
      }
      const result = await db.prepare(`UPDATE invitations SET answer=?
        WHERE id=? AND round=? AND expires>? AND answer IS NULL`).bind(payload, id, round, now).run();
      if (result.meta.changes) return reply(201);
    }
    if (method === 'DELETE') {
      const result = await db.prepare('DELETE FROM invitations WHERE id=? AND round=? AND expires>?')
        .bind(id, round, now).run();
      if (result.meta.changes) return reply(204);
    }
    if (method === 'GET' && part === 'offer') {
      const slot = await db.prepare('SELECT round, offer FROM invitations WHERE id=? AND expires>? AND answer IS NULL')
        .bind(id, now).first();
      return slot ? reply(200, new Uint8Array(slot.offer), slot.round) : reply(404);
    }
    const slot = await db.prepare('SELECT round, answer, expires FROM invitations WHERE id=? AND expires>?')
      .bind(id, now).first();
    if (!slot) return reply(404);
    if (slot.round !== round || method !== 'GET') return reply(409);
    if (slot.expires - now < 14000) {
      const result = await db.prepare('UPDATE invitations SET expires=? WHERE id=? AND round=? AND expires>?')
        .bind(now + lifetimeMs, id, round, now).run();
      if (!result.meta.changes) return reply(409);
    }
    if (slot.answer) return reply(200, new Uint8Array(slot.answer));
    // New hosts allow an 8s long-poll, with the same answer check interval.
    const checks = request.headers.get('Prefer') === 'wait=8' ? 5 : 1;
    for (let i = 0; i < checks; i++) {
      await new Promise(resolve => setTimeout(resolve, 1600));
      const latest = await db.prepare('SELECT round, answer FROM invitations WHERE id=? AND expires>?')
        .bind(id, Date.now()).first();
      if (!latest) return reply(404);
      if (latest.round !== round) return reply(409);
      if (latest.answer) return reply(200, new Uint8Array(latest.answer));
    }
    return reply(204);
  }
};
