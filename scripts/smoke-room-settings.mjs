import assert from 'node:assert/strict';
import { chromium } from '../web/node_modules/playwright-core/index.mjs';

const base = process.env.LOBBY_URL || 'http://127.0.0.1:8080';
const browser = await chromium.launch();
const rooms = [], contexts = [];
async function api(path, token, body, method = 'POST') {
  const response = await fetch(base + path, { method, headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` }, body: body === undefined ? undefined : JSON.stringify(body) });
  const value = await response.json();
  assert(response.ok, `${path}: ${JSON.stringify(value)}`);
  return value;
}
async function wait(check, label) {
  for (let i = 0; i < 300; i++) { const value = await check(); if (value) return value; await new Promise(resolve => setTimeout(resolve, 50)); }
  throw new Error(`Timeout: ${label}`);
}
async function viewer(token, id) {
  const context = await browser.newContext(); contexts.push(context);
  await context.addInitScript(token => { localStorage.setItem('lobby-token-v1', token); localStorage.setItem('lobby-locale-v1', 'zh') }, token);
  const page = await context.newPage(), frames = [], errors = [];
  page.on('pageerror', error => errors.push(error.message));
  page.on('websocket', socket => socket.on('framereceived', frame => frames.push(JSON.parse(String(frame.payload)))));
  await page.goto(`${base}/rooms/${id}`);
  await page.locator('.room-settings-summary').waitFor();
  return { page, frames, errors };
}
async function edit(client, mode, capacity, changes = {}) {
  await client.page.getByRole('button', { name: '修改人数与玩法', exact: true }).click();
  const dialog = client.page.getByRole('dialog', { name: '修改人数与玩法' });
  await dialog.locator('select').nth(0).selectOption(mode);
  await dialog.locator('select').nth(1).selectOption(String(capacity));
  for (const [label, value] of Object.entries(changes)) {
    const field = dialog.locator('label').filter({ hasText: label }).locator('input, select');
    if (typeof value === 'boolean') await field.selectOption({ label: value ? '开启' : '关闭' });
    else await field.fill(String(value));
  }
  await dialog.getByRole('button', { name: '保存', exact: true }).click();
  await dialog.waitFor({ state: 'detached' });
}
try {
  for (const game of ['upside-down-world', 'entropy-war', 'cheese-thief']) {
    const players = await Promise.all(['房主', '客人'].map(nickname => api('/api/auth/guest', '', { nickname: `${game.slice(0,6)}-${nickname}` })));
    const room = await api('/api/rooms', players[0].token, { gameId: game, mode: game === 'upside-down-world' ? 'standard-2' : 'standard', maxPlayers: 2 });
    rooms.push({ id: room.id, token: players[0].token });
    await api(`/api/rooms/${room.id}/join`, players[1].token, {});
    const host = await viewer(players[0].token, room.id), guest = await viewer(players[1].token, room.id);
    assert.equal(await guest.page.getByRole('button', { name: '修改人数与玩法', exact: true }).count(), 0);
    if (game === 'upside-down-world') {
      await edit(host, 'standard-4', 4);
      await wait(() => guest.page.locator('.room-settings-summary').innerText().then(text => text.includes('4 人')), 'guest sees four seats');
      assert(await host.page.locator('.stage-overlay button').isDisabled());
      await edit(host, 'brawl', 2);
    } else if (game === 'entropy-war') await edit(host, 'standard', 3, { '部署轮数': 3, '事件卡：搜捕': 5 });
    else await edit(host, 'standard', 6, { '背锅鼠模式（6人以上）': true });
    const saved = await api(`/api/rooms/${room.id}`, players[0].token, undefined, 'GET');
    assert.equal(saved.maxPlayers, game === 'upside-down-world' ? 2 : game === 'entropy-war' ? 3 : 6);
    await host.page.reload();
    await host.page.locator('.stage-overlay button').click();
    const state = await wait(() => host.frames.findLast(frame => frame.type === 'state')?.state, 'new configured game state');
    if (game === 'upside-down-world') assert.equal(state.mode, 'brawl');
    else if (game === 'entropy-war') { assert.equal(state.config.slots, 3); assert.equal(state.config.eventCounts.search, 5); }
    else { assert.equal(state.capacity, 6); assert.equal(state.players.length, 6); assert.equal(state.scapegoat, true); }
    assert.deepEqual(host.errors, []); assert.deepEqual(guest.errors, []);
    console.log(`PASS ${game}: host settings, guest sync, reload persistence and actual service configuration`);
  }
} finally {
  for (const room of rooms) await api(`/api/rooms/${room.id}`, room.token, undefined, 'DELETE');
  for (const context of contexts) await context.close();
  await browser.close();
}
