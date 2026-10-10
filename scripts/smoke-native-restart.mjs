import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import { once } from 'node:events';
import { mkdtempSync, rmSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = fileURLToPath(new URL('..', import.meta.url));
const temp = mkdtempSync(join(tmpdir(), 'native-restart-'));
const probe = createServer(); probe.listen(0, '127.0.0.1'); await once(probe, 'listening');
const port = probe.address().port; probe.close(); await once(probe, 'close');
const base = `http://127.0.0.1:${port}`;
const env = { ...process.env, SERVER_HOST: '127.0.0.1', SERVER_PORT: String(port), SERVER_PUBLIC_URL: base, DATABASE_DRIVER: 'sqlite', DATABASE_DSN: join(temp, 'lobby.db'), STORAGE_LOCAL_PATH: join(temp, 'storage'), SECURITY_JWT_SECRET: 'isolated-restart-test-secret' };
let child, logs = '';
const sockets = [];
async function wait(check, label) { for (let i=0;i<200;i++){if(await check())return;await new Promise(r=>setTimeout(r,50));}throw new Error(`${label}\n${logs}`); }
async function start(){child=spawn(join(root,'release/lobby-server'),[],{cwd:root,env,stdio:['ignore','pipe','pipe']});child.stdout.on('data',x=>logs+=x);child.stderr.on('data',x=>logs+=x);await wait(async()=>{try{return(await fetch(base+'/health')).ok;}catch{return false;}},'server startup');}
async function stop(signal){const done=once(child,'exit');child.kill(signal);await done;child=null;}
async function api(path,token,body){const r=await fetch(base+path,{method:'POST',headers:{'Content-Type':'application/json',...(token?{Authorization:`Bearer ${token}`}:{})},body:JSON.stringify(body||{})});const v=await r.json();assert(r.ok,JSON.stringify(v));return v;}
async function connect(token,id){const ws=new WebSocket(`${base.replace('http:','ws:')}/ws/relay?room=${id}&token=${token}`);const frames=[];ws.addEventListener('message',e=>frames.push(JSON.parse(e.data)));sockets.push(ws);await wait(()=>frames.some(m=>m.type==='state'),'initial state');return{ws,frames};}
async function act(c,a,id){c.ws.send(JSON.stringify({type:'action',action:a,actionId:id}));await wait(()=>c.frames.some(m=>m.actionId===id),'action reply');const reply=c.frames.find(m=>m.actionId===id);assert.equal(reply.type,'action-ack',JSON.stringify(reply));await wait(()=>c.frames.some(m=>m.type==='state'&&m.meta.revision>=reply.revision),'state after action');return c.frames.findLast(m=>m.type==='state');}

try{
 const seed=spawnSync('go',['run','./cmd/e2eseed','-db',env.DATABASE_DSN,'-storage',env.STORAGE_LOCAL_PATH,'-package',resolve(root,'../upside-down-world/lobby-package.zip')],{cwd:root,stdio:'inherit'});assert.equal(seed.status,0);
 await start();
 const a=await api('/api/auth/guest','',{nickname:'restart-A'}),b=await api('/api/auth/guest','',{nickname:'restart-B'});
 const r=await api('/api/rooms',a.token,{gameId:'upside-down-world',mode:'standard-2'});await api(`/api/rooms/${r.id}/join`,b.token);await api(`/api/rooms/${r.id}/start`,a.token);
 let host=await connect(a.token,r.id);
 const before=await act(host,{type:'castle',q:-5,r:0},'durable-castle');
 await stop('SIGKILL');
 await start();
 host=await connect(a.token,r.id);const guest=await connect(b.token,r.id);
 const recovered=host.frames.findLast(m=>m.type==='state');assert.deepEqual(recovered.state,before.state);assert.equal(recovered.meta.revision,before.meta.revision);
 await act(host,{type:'castle',q:-5,r:0},'durable-castle');
 const next=await act(guest,{type:'castle',q:5,r:0},'next-castle');assert.equal(next.state.phase,'draft');assert.equal(next.meta.revision,3);
 for(const c of [host,guest])assert(c.frames.every(m=>!m.states),'private map leak');
 console.log('PASS hard process restart: same seats/state/revision, persisted action deduplication, continued guest action');
}finally{
 for(const ws of sockets)ws.close();
 if(child)await stop('SIGTERM');
 rmSync(temp,{recursive:true,force:true});
}
