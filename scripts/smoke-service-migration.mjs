import assert from 'node:assert/strict';
import { readFileSync, writeFileSync } from 'node:fs';

const [mode, fixture] = process.argv.slice(2);
assert(['prepare', 'verify'].includes(mode) && fixture, 'Usage: node scripts/smoke-service-migration.mjs prepare|verify <fixture.json>');
const base = process.env.LOBBY_URL || 'http://127.0.0.1:8080';
const sockets = [];
async function api(path, token, body, method = 'POST') {
  const response = await fetch(base + path, { method, headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` }, body: body === undefined ? undefined : JSON.stringify(body) });
  const value = await response.json();
  assert(response.ok, `${path}: ${JSON.stringify(value)}`);
  return value;
}
async function wait(check, label) {
  for (let i = 0; i < 400; i++) {
    const value = check();
    if (value) return value;
    await new Promise(resolve => setTimeout(resolve, 50));
  }
  throw new Error(`Timeout: ${label}`);
}
async function connect(token, room) {
  const ws = new WebSocket(`${base.replace('http:', 'ws:').replace('https:', 'wss:')}/ws/relay?room=${room}&token=${token}`);
  const frames = [];
  sockets.push(ws);
  ws.addEventListener('message', event => frames.push(JSON.parse(event.data)));
  await wait(() => frames.some(frame => frame.type === 'state'), 'state');
  return { ws, frames };
}
async function action(client, value, id) {
  client.ws.send(JSON.stringify({ type: 'action', action: value, actionId: id }));
  const ack = await wait(() => client.frames.find(frame => frame.actionId === id), 'action acknowledgement');
  assert.equal(ack.type, 'action-ack', JSON.stringify(ack));
  return await wait(() => client.frames.findLast(frame => frame.type === 'state' && frame.meta.revision >= ack.revision), 'action state');
}
try {
  if (mode === 'prepare') {
    const health = await (await fetch(base + '/health')).json();
    assert(!health.version.includes('services'), 'Prepare against the old built-in-engine server');
    const rooms = [];
    for (const [gameId, gameMode] of [['upside-down-world', 'standard-2'], ['entropy-war', 'standard'], ['cheese-thief', 'standard']]) {
      const players = await Promise.all(['A', 'B'].map(nickname => api('/api/auth/guest', '', { nickname: `migration-${nickname}` })));
      const room = await api('/api/rooms', players[0].token, { gameId, mode: gameMode });
      const saved = { gameId, room: room.id, players };
      rooms.push(saved);
      writeFileSync(fixture, JSON.stringify(rooms), { mode: 0o600 });
      await api(`/api/rooms/${room.id}/join`, players[1].token, {});
      await api(`/api/rooms/${room.id}/start`, players[0].token, {});
      const host = await connect(players[0].token, room.id);
      saved.before = gameId === 'upside-down-world'
        ? await action(host, { type: 'castle', q: -5, r: 0 }, 'migration-castle')
        : host.frames.findLast(frame => frame.type === 'state');
      writeFileSync(fixture, JSON.stringify(rooms), { mode: 0o600 });
    }
    console.log('PASS prepared three real legacy engine snapshots; stop, back up, import services and upgrade before verify');
  } else {
    const rooms = JSON.parse(readFileSync(fixture, 'utf8'));
    for (const saved of rooms) {
      const host = await connect(saved.players[0].token, saved.room);
      const recovered = host.frames.findLast(frame => frame.type === 'state');
      assert.equal(recovered.meta.protocol, 'lobby-game/1');
      assert(recovered.meta.revision >= saved.before.meta.revision);
      assert(recovered.state && Object.keys(recovered.state).length > 0);
      if (saved.gameId !== 'cheese-thief') assert.deepEqual(recovered.state, saved.before.state);
      if (saved.gameId === 'upside-down-world') {
        const duplicate = await action(host, { type: 'castle', q: -5, r: 0 }, 'migration-castle');
        assert.equal(duplicate.meta.revision, saved.before.meta.revision);
        const guest = await connect(saved.players[1].token, saved.room);
        const next = await action(guest, { type: 'castle', q: 5, r: 0 }, 'migration-next-castle');
        assert.equal(next.state.phase, 'draft');
      }
      assert(host.frames.every(frame => !frame.states), 'private state map leaked');
      await api(`/api/rooms/${saved.room}`, saved.players[0].token, undefined, 'DELETE');
      console.log(`PASS migrated ${saved.gameId}: old room/frontend, seats and server snapshot recovered`);
    }
  }
} finally {
  for (const ws of sockets) ws.close();
}
