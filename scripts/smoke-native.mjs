import assert from 'node:assert/strict';
import { chromium } from '../web/node_modules/playwright-core/index.mjs';

const base = process.env.LOBBY_URL || 'http://127.0.0.1:8080';
const browser = await chromium.launch();
const only = process.argv[2];
const opened = [];
async function api(path, token, body, method = 'POST') {
  const r = await fetch(`${base}${path}`, { method, headers: { 'Content-Type': 'application/json', ...(token ? { Authorization: `Bearer ${token}` } : {}) }, body: body === undefined ? undefined : JSON.stringify(body) });
  const value = await r.json();
  assert(r.ok, `${path}: ${JSON.stringify(value)}`);
  return value;
}
async function until(check, label, timeout = 15000) {
  const end = Date.now() + timeout;
  while (Date.now() < end) { const value = await check(); if (value) return value; await new Promise(r => setTimeout(r, 40)); }
  throw new Error(`Timeout: ${label}`);
}
async function client(token, id) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 1000 } });
  await context.addInitScript(token => localStorage.setItem('lobby-token-v1', token), token);
  const page = await context.newPage();
  const frames = [], errors = [], sent = [];
  page.on('pageerror', e => errors.push(e.message));
  page.on('websocket', ws => {
    ws.on('framereceived', f => { const m = JSON.parse(String(f.payload)); if (m.type === 'state') { assert(!m.states, 'private state map leaked'); assert.equal(m.meta.engine, 'go-1'); } frames.push(m); });
    ws.on('framesent', f => sent.push(JSON.parse(String(f.payload))));
  });
  await page.goto(`${base}/rooms/${id}`);
  await page.locator('#stage-iframe').waitFor();
  const frame = await until(() => page.frames().find(f => f.parentFrame() && f.url().includes('/games/')), 'game iframe');
  await until(() => frames.some(f => f.type === 'state'), 'native state');
  await frame.waitForFunction(() => document.querySelector('#app')?.textContent?.length > 30);
  return { page, frame, frames, errors, sent, context, token, id, state: () => frames.findLast(f => f.type === 'state')?.state };
}
async function action(c, command) {
  const id = crypto.randomUUID();
  await c.frame.evaluate(({ command, id }) => parent.postMessage({ source: 'game', message: { type: 'action', action: command, actionId: id } }, '*'), { command, id });
  const response = await until(() => c.frames.find(m => m.actionId === id), `action ${JSON.stringify(command)}`);
  assert.equal(response.type, 'action-ack', JSON.stringify(response));
  await until(() => c.frames.some(f => f.type === 'state' && f.meta.revision >= response.revision), 'acknowledged state');
  return c.state();
}
async function room(game, mode, config = {}) {
  const host = await api('/api/auth/guest', '', { nickname: `Go-${game}-A` });
  const guest = await api('/api/auth/guest', '', { nickname: `Go-${game}-B` });
  await api('/api/auth/profile', host.token, { avatarUrl: '/avatars/fox.png' }, 'PUT');
  await api('/api/auth/profile', guest.token, { avatarUrl: '/avatars/panda.png' }, 'PUT');
  const r = await api('/api/rooms', host.token, { gameId: game, mode, config });
  opened.push({ id: r.id, token: host.token });
  await api(`/api/rooms/${r.id}/join`, guest.token, {});
  await api(`/api/rooms/${r.id}/start`, host.token);
  return { id: r.id, tokens: [host.token, guest.token], clients: await Promise.all([client(host.token, r.id), client(guest.token, r.id)]) };
}
async function cleanup(r) {
  for (const c of r.clients) { assert.deepEqual(c.errors, [], 'browser errors'); assert(!c.sent.some(m => ['state', 'game-over'].includes(m.type)), 'browser performed authoritative settlement'); }
  await api(`/api/rooms/${r.id}`, r.tokens[0], undefined, 'DELETE');
  opened.splice(opened.findIndex(x => x.id === r.id), 1);
  for (const c of r.clients) await c.context.close();
}

try {
  if (!only || only === 'world') {
  const w = await room('upside-down-world', 'standard-2');
  const [a, b] = w.clients;
  await action(a, { type: 'castle', q: -5, r: 0 });
  await action(b, { type: 'castle', q: 5, r: 0 });
  for (const [i, hero] of ['berserker', 'ranger', 'priest', 'knight', 'heavy', 'mage'].entries()) await action(w.clients[i % 2], { type: 'draft', heroType: hero });
  await until(() => b.state()?.phase === 'battle', 'battle');
  const distance = (a, b) => Math.max(Math.abs(a.q-b.q),Math.abs(a.r-b.r),Math.abs(a.q+a.r-b.q-b.r));
  const plain = b.state().tiles.filter(t => t.terrain === 'plain' && !t.castle);
  const origin = plain.find(t => distance(t,{q:5,r:0})<=2 && plain.some(p => distance(t,p)===1));
  const target = plain.find(t => distance(t,origin)===1);
  assert(origin && target, 'plain move route');
  await action(b, { type: 'select', heroId: 'ranger' });
  await action(b, { type: 'deploy', heroId: 'ranger', q: origin.q, r: origin.r });
  await action(b, { type: 'end' });
  await action(a, { type: 'end' });
  await action(b, { type: 'select', heroId: 'ranger' });
  await a.frame.evaluate(() => { window.requestAnimationFrame = () => 0; });
  await b.frame.locator('[data-action="move-mode"]').click();
  const point = await b.frame.evaluate(t => window.__udwDebug.tilePixel(t.q, t.r), target);
  const box = await b.page.locator('#stage-iframe').boundingBox();
  await b.page.mouse.click(box.x + point.x, box.y + point.y);
  await until(() => b.state()?.heroes.find(h => h.id === 'ranger').q === target.q && b.state()?.heroes.find(h => h.id === 'ranger').r === target.r, 'guest UI move while host RAF paused');
  await b.frame.locator('[data-action="undo"]').click();
  await until(() => b.state()?.heroes.find(h => h.id === 'ranger').q === origin.q && b.state()?.heroes.find(h => h.id === 'ranger').r === origin.r, 'guest UI undo');
  await a.context.close();
  await action(b, { type: 'move', heroId: 'ranger', q: target.q, r: target.r });
  await b.page.reload();
  b.frame = await until(() => b.page.frames().find(f => f.parentFrame() && f.url().includes('/games/')), 'reloaded game iframe');
  await b.frame.locator('[data-action="undo"]').click();
  await until(() => b.state()?.heroes.find(h => h.id === 'ranger').q === origin.q && b.state()?.heroes.find(h => h.id === 'ranger').r === origin.r, 'undo after browser reload');
  await cleanup(w);
  console.log('PASS world: real iframe move/undo, paused and disconnected host, reload');
  }

  if (!only || only === 'combat') {
    const r = await room('upside-down-world', 'standard-2', { seed: 1 });
    const [host, guest] = r.clients;
    const observer = await api('/api/auth/guest', '', { nickname: 'Go-combat-observer' });
    await api(`/api/rooms/${r.id}/join`, observer.token, {});
    r.clients.push(await client(observer.token, r.id));
    await action(host, { type: 'castle', q: -1, r: 0 });
    await action(guest, { type: 'castle', q: 1, r: 0 });
    for (const [i, hero] of ['mage', 'knight', 'priest', 'ranger', 'berserker', 'heavy'].entries()) await action(r.clients[i % 2], { type: 'draft', heroType: hero });
    const distance = (a, b) => Math.max(Math.abs(a.q-b.q),Math.abs(a.r-b.r),Math.abs(a.q+a.r-b.q-b.r));
    const tiles = guest.state().tiles;
    let source, target;
    for (const tile of tiles.filter(t => t.terrain === 'camp' && distance(t, { q: -1, r: 0 }) <= 2)) {
      target = tiles.find(t => !t.castle && t.terrain === 'plain' && distance(t, { q: 1, r: 0 }) <= 2 && distance(t, tile) > 0 && distance(t, tile) <= 2);
      if (target) { source = tile; break; }
    }
    assert(source && target, 'deployment route for combat');
    await action(guest, { type: 'select', heroId: 'knight' });
    await action(guest, { type: 'deploy', heroId: 'knight', q: target.q, r: target.r });
    await action(guest, { type: 'end' });
    await action(host, { type: 'select', heroId: 'mage' });
    await action(host, { type: 'deploy', heroId: 'mage', q: source.q, r: source.r });
    await action(host, { type: 'end' });
    await action(guest, { type: 'end' });
    await action(host, { type: 'select', heroId: 'mage' });
    await action(host, { type: 'attack', heroId: 'mage', targetId: 'knight' });
    for (const c of r.clients) await until(() => c.frame.locator('.combat-effects').evaluate(el => el.dataset.effectActive === 'true' && el.dataset.combatKind === 'bolt'), 'attack FX on every viewer');
    assert(await host.frame.locator('[data-action="undo"]').isEnabled(), 'attack FX locked undo');
    const attackedHP = host.state().heroes.find(h => h.id === 'knight').hp[0];
    await action(host, { type: 'skill', heroId: 'mage' });
    for (const c of r.clients) await until(() => c.frame.locator('.combat-effects').evaluate(el => el.dataset.effectActive === 'true' && el.dataset.combatKind === 'arcane'), 'queued skill FX on every viewer');
    await host.frame.locator('[data-action="undo"]').click();
    for (const c of r.clients) {
      await until(() => c.state()?.heroes.find(h => h.id === 'knight').hp[0] === attackedHP, 'skill undo state');
      await until(() => c.frame.locator('.combat-effects').evaluate(el => el.dataset.effectActive === 'false'), 'undo cancels FX');
    }
    await cleanup(r);
    console.log('PASS combat: actual Go attack/skill events animate on host, guest and spectator; queued skill and immediate undo');
  }

  if (!only || only === 'restart') {
    const r = await room('upside-down-world', 'brawl', { seed: 1 });
    let current = r.clients[0].state();
    for (const hero of ['berserker', 'ranger', 'mage', 'knight']) current = await action(r.clients[current.currentPlayer], { type: 'draft', heroType: hero });
    for (let turn = 0; turn < 50 && current.phase !== 'finished'; turn++) current = await action(r.clients[current.currentPlayer], { type: 'end' });
    assert.equal(current.phase, 'finished');
    for (const client of r.clients) await client.frame.locator('.victory-dialog').waitFor();
    const downloadPromise = r.clients[0].page.waitForEvent('download');
    await r.clients[0].frame.locator('[data-action="save-result"]').click();
    assert.equal((await downloadPromise).suggestedFilename(), '反转大陆-结算.png');
    await r.clients[0].frame.locator('[data-action="new-game"]').click();
    for (const client of r.clients) {
      await until(() => client.frames.some(m => m.type === 'state' && m.meta.matchSeq === 2 && m.state.phase === 'draft'), 'new authoritative match');
      client.frame = await until(() => client.page.frames().find(frame => frame.parentFrame() && frame.url().includes('/games/')), 'new match iframe');
      await client.frame.locator('.draft-screen').waitFor();
      assert.equal(await client.frame.locator('.victory-dialog').count(), 0);
      assert(!(await client.frame.locator('body').innerText()).includes(r.id), 'internal room id still displayed');
    }
    await cleanup(r);
    console.log('PASS restart: finished authoritative match, PNG download, one-click next game for host and guest');
  }

  if (!only || only === 'entropy') {
  const e = await room('entropy-war', 'standard');
  const [ea, eb] = e.clients;
  for (const [i, cell] of ['TL', 'CT', 'TR', 'E2'].entries()) await action(e.clients[[0,1,1,0][i]], { type: 'setup', destination: cell });
  for (const [i, c] of e.clients.entries()) { await until(() => c.state()?.phase === 'deploy', 'entropy deployment'); assert(c.state().players[1-i].hand.every(x => x === '?')); assert(c.state().players[i].hand.every(x => x !== '?')); }
  await ea.context.close();
  await cleanup(e);
  console.log('PASS entropy: Go snake setup, per-seat hand privacy, rendered iframe');
  }

  if (!only || only === 'cheese') {
  const c = await room('cheese-thief', 'standard');
  let [ca, cb] = c.clients;
  await action(ca, { action: 'start' });
  await until(() => cb.state()?.phase === 'reveal', 'cheese reveal');
  for (const p of c.clients) { assert(p.state().players.every(p => p.role === undefined)); await action(p, { action: 'confirm', wake: p.state().me.dice[0] }); }
  await until(() => cb.state()?.phase === 'night', 'server night');
  await ca.context.close();
  await until(() => cb.state()?.phase === 'discussion', 'server night while host offline', 140000);
  ca = await client(c.tokens[0], c.id); c.clients[0] = ca;
  await action(ca, { action: 'beginVote' });
  await action(cb, { action: 'beginVote' });
  await until(() => ca.state()?.phase === 'voting' && cb.state()?.phase === 'voting', 'voting');
  await action(ca, { action: 'vote', target: 'p2' });
  await action(cb, { action: 'vote', target: 'p1' });
  await until(() => cb.state()?.phase === 'result', 'result');
  await until(() => cb.frames.some(m => m.type === 'recorded'), 'server settlement');
  await cb.frame.locator('.scroll-result').waitFor();
  assert((await cb.frame.locator('.scroll-result').innerText()).includes('Go-cheese-thief-A'), 'result missing player name');
  assert.equal(await cb.frame.locator('.result-avatar').first().getAttribute('src'), '/avatars/fox.png');
  await until(() => cb.frame.locator('.result-avatar').first().evaluate(el => el.naturalWidth === 192), 'generated player avatar');
  assert((await cb.frame.locator('.role-thumb').first().boundingBox()).width <= 64, 'role card remains oversized');
  await cb.frame.evaluate(() => { window.__resultNode = document.querySelector('.scroll-result'); });
  await new Promise(r => setTimeout(r, 2200));
  assert(await cb.frame.evaluate(() => window.__resultNode && window.__resultNode === document.querySelector('.scroll-result')), 'result scroll DOM was rebuilt');
  await cleanup(c);
  console.log('PASS cheese: private deal, 20-second server clock with host offline, voting, recorded result, stable result DOM');
  }
} finally {
  for (const r of opened) await api(`/api/rooms/${r.id}`, r.token, undefined, 'DELETE');
  await browser.close();
}
