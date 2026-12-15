const pathPattern = /^\/linkdesk\/direct\/v1\/fixed\/([a-f0-9]{64})\/(offer|answer)$/;
const lifetimeMs = 20000;
const maxBody = 12064;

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
    if (!match || !(env.HOST_IDS || '').split(/\s+/).includes(match[1])) return reply(404);
    const [, id, part] = match;
    const method = request.method;
    if (!['GET', 'PUT'].includes(method) && !(method === 'DELETE' && part === 'offer')) return reply(405);
    if ((part === 'offer' && method !== 'GET') || (part === 'answer' && method === 'GET')) {
      if (!await ownsMailbox(request.headers.get('Authorization') || '', id)) return reply(403);
    }
    const round = request.headers.get('X-LinkDesk-Round') || '';
    if (!(method === 'GET' && part === 'offer') && !/^[a-f0-9]{32}$/i.test(round)) return reply(400);
    const db = env.SIGNAL;
    const now = Date.now();
    if (method === 'PUT') {
      const payload = await readPayload(request);
      if (!payload) return reply(400);
      if (part === 'offer') {
        await db.prepare(`INSERT INTO invitations (id, round, offer, expires) VALUES (?, ?, ?, ?)
          ON CONFLICT (id) DO UPDATE SET round=excluded.round, offer=excluded.offer,
          answer=NULL, expires=excluded.expires
          WHERE invitations.round<>excluded.round OR invitations.expires<=?`)
          .bind(id, round, payload, now + lifetimeMs, now).run();
        return reply(201);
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
    // Old hosts poll again after one second. A short long-poll also keeps two
    // idle hosts within the free daily request quota and only renews live rounds.
    await new Promise(resolve => setTimeout(resolve, 1600));
    const latest = await db.prepare('SELECT round, answer FROM invitations WHERE id=? AND expires>?')
      .bind(id, Date.now()).first();
    if (!latest) return reply(404);
    if (latest.round !== round) return reply(409);
    return latest.answer ? reply(200, new Uint8Array(latest.answer)) : reply(204);
  }
};
