import assert from 'node:assert/strict';
import {spawn,spawnSync} from 'node:child_process';
import {once} from 'node:events';
import {mkdtempSync,readFileSync,writeFileSync,mkdirSync,rmSync,cpSync,chmodSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
import {createServer} from 'node:net';
import {createHash} from 'node:crypto';

const root=fileURLToPath(new URL('..',import.meta.url)),temp=mkdtempSync(join(tmpdir(),'independent-game-'));
const containerMode=process.argv.includes('--container'),containerName=`lobby-runtime-smoke-${process.pid}`,networkName=`${containerName}-games`;
const image=process.env.LOBBY_IMAGE||`upside-down-lobby:${readFileSync(join(root,'VERSION'),'utf8').trim()}`;
let containerStarted=false,networkCreated=false;
if(containerMode)chmodSync(temp,0o777);
const probe=createServer();probe.listen(0,'127.0.0.1');await once(probe,'listening');const port=probe.address().port;probe.close();await once(probe,'close');
const base=`http://127.0.0.1:${port}`,secret='independent-runtime-test-secret',db=join(temp,'lobby.db');
const env={...process.env,DATABASE_DRIVER:'sqlite',DATABASE_DSN:db,STORAGE_LOCAL_PATH:join(temp,'storage'),SECURITY_JWT_SECRET:secret,SECURITY_SUPER_ADMIN_EMAIL:'test-admin@example.com',SECURITY_SUPER_ADMIN_PASSWORD:'test-password-2026'};
let server;const sockets=[];
const hash=file=>createHash('sha256').update(readFileSync(file)).digest('hex');
const lobbyHash=hash(join(root,'release/lobby-server'));
function run(program,args,cwd=root,extra={}){const result=spawnSync(program,args,{cwd,env:{...env,...extra},encoding:'utf8',timeout:180000});if(result.status!==0)throw new Error(`${program} ${args.join(' ')}\n${result.stdout}\n${result.stderr}`);return result.stdout.trim();}
async function wait(check,label){for(let n=0;n<200;n++){if(await check())return;await new Promise(r=>setTimeout(r,50));}throw new Error(label);}
async function start(){
 if(containerMode){
  if(!networkCreated){run('docker',['network','create',networkName]);networkCreated=true;}
  if(process.argv.includes('--powershell')){
   const envFile=join(temp,'container.env');
   writeFileSync(envFile,`DATABASE_DRIVER=sqlite\nDATABASE_DSN=/app/data/lobby.db\nSTORAGE_LOCAL_PATH=/app/data/storage\nSECURITY_JWT_SECRET=${secret}\nSECURITY_SUPER_ADMIN_EMAIL=test-admin@example.com\nSECURITY_SUPER_ADMIN_PASSWORD=test-password-2026\n`,{mode:0o600});
   run('pwsh',['-NoProfile','-File',join(root,'scripts/start-docker-windows.ps1'),'-ImageName',image.slice(0,image.lastIndexOf(':')),'-Version',image.slice(image.lastIndexOf(':')+1),'-ContainerName',containerName,'-Port',String(port),'-DataDirectory',temp,'-EnvFile',envFile,'-EnableGameDocker','-GameNetwork',networkName]);containerStarted=true;
  }else{
  run('docker',['run','-d','--name',containerName,'--platform','linux/amd64','--network',networkName,'--group-add','0','-p',`127.0.0.1:${port}:8080`,'--mount',`type=bind,source=${temp},target=/app/data`,'--mount','type=bind,source=/var/run/docker.sock,target=/var/run/docker.sock','-e',`GAME_RUNTIME_DOCKER_NETWORK=${networkName}`,'-e','DATABASE_DRIVER=sqlite','-e','DATABASE_DSN=/app/data/lobby.db','-e','STORAGE_LOCAL_PATH=/app/data/storage','-e',`SECURITY_JWT_SECRET=${secret}`,'-e','SECURITY_SUPER_ADMIN_EMAIL=test-admin@example.com','-e','SECURITY_SUPER_ADMIN_PASSWORD=test-password-2026',image]);containerStarted=true;
  }
 }else{server=spawn(join(root,'release/lobby-server'),['-config','missing.yaml','-port',String(port)],{cwd:root,env,stdio:['ignore','pipe','pipe']});server.stdout.on('data',()=>{});server.stderr.on('data',x=>process.stderr.write(x));}
 await wait(async()=>{try{return(await fetch(base+'/health')).ok}catch{return false}},'server startup');
}
async function stop(){if(containerStarted){run('docker',['stop',containerName]);run('docker',['rm',containerName]);containerStarted=false;}if(server&&server.exitCode===null){const ended=once(server,'exit');server.kill('SIGTERM');await ended;}server=null;}
async function api(path,token,body,method='POST'){const r=await fetch(base+path,{method,headers:{Authorization:`Bearer ${token}`,'Content-Type':'application/json'},body:body===undefined?undefined:JSON.stringify(body)});const v=await r.json();assert(r.ok,`${path}: ${JSON.stringify(v)}`);return v;}
async function socket(token,id){const ws=new WebSocket(`${base.replace('http:','ws:')}/ws/relay?room=${id}&token=${token}`);const frames=[];ws.addEventListener('message',e=>frames.push(JSON.parse(e.data)));sockets.push(ws);await wait(()=>frames.some(m=>m.type==='state'),'initial state');return{ws,frames};}
async function action(c,id,revision){c.ws.send(JSON.stringify({type:'action',actionId:id,action:{type:'increment'}}));await wait(()=>c.frames.some(m=>m.actionId===id),'ack');const ack=c.frames.find(m=>m.actionId===id);assert.equal(ack.type,'action-ack',JSON.stringify(ack));assert.equal(ack.revision,revision);await wait(()=>c.frames.some(m=>m.type==='state'&&m.meta.revision>=revision),'state');return c.frames.findLast(m=>m.type==='state');}
function pack(version,kind){
 const stage=join(temp,`package-${version}`);mkdirSync(join(stage,'runtime'),{recursive:true});cpSync(join(root,'sdk/game-service/examples/counter/index.html'),join(stage,'index.html'));
 const spec={protocol:'lobby-game/1',engineVersion:'counter-v1',kind};
  if(kind==='executable'){const name=process.platform==='win32'&&!containerMode?'service.exe':'service';const binary=join(stage,'runtime',name);run('go',['build','-trimpath','-ldflags','-s -w','-o',binary,'./examples/counter'],join(root,'sdk/game-service'),containerMode?{GOOS:'linux',GOARCH:'amd64',CGO_ENABLED:'0'}:{});const platform=containerMode?'linux-amd64':(process.platform==='win32'?'windows':process.platform)+'-'+(process.arch==='x64'?'amd64':process.arch);spec.executables={[platform]:{path:`runtime/${name}`,sha256:hash(binary)}}}
 else{const binary=join(stage,'game-service');run('go',['build','-trimpath','-ldflags','-s -w','-o',binary,'./examples/counter'],join(root,'sdk/game-service'),{GOOS:'linux',GOARCH:'amd64',CGO_ENABLED:'0'});writeFileSync(join(stage,'Dockerfile'),'FROM alpine:3.20\nWORKDIR /game\nCOPY game-service /game/service\nUSER 65532:65532\nENV GAME_SERVICE_HOST=0.0.0.0\nENTRYPOINT ["/game/service"]\n');const tag=`lobby-counter-test:${version}`;run('docker',['build','--platform','linux/amd64','-t',tag,'.'],stage);const image=run('docker',['image','inspect',tag,'--format','{{.Id}}']);const archive=join(stage,'runtime/image.tar');run('docker',['save','-o',archive,tag]);spec.docker={path:'runtime/image.tar',sha256:hash(archive),image,port:8080};rmSync(binary);rmSync(join(stage,'Dockerfile'));}
 writeFileSync(join(stage,'manifest.json'),JSON.stringify({gameId:'counter-demo',name:'独立计数游戏',version,entry:'index.html',modes:[{id:'duel',name:'对战',minPlayers:2,maxPlayers:2}],runtime:spec}));
 const zip=join(temp,`counter-${version}.zip`);run('python3',['-c','import pathlib,zipfile,sys; root=pathlib.Path(sys.argv[1]); z=zipfile.ZipFile(sys.argv[2],"w",zipfile.ZIP_DEFLATED); [z.write(p,p.relative_to(root).as_posix()) for p in root.rglob("*") if p.is_file()]; z.close()',stage,zip]);return{zip,spec};
}
async function publish(admin,version,kind){const {zip,spec}=pack(version,kind);const form=new FormData();form.append('package',new Blob([readFileSync(zip)]),'counter.zip');const uploaded=await fetch(base+'/api/admin/games/upload',{method:'POST',headers:{Authorization:`Bearer ${admin}`},body:form});assert(uploaded.ok,await uploaded.text());try{await api('/api/admin/games/counter-demo/publish',admin,{version});}catch(error){await api(`/api/admin/games/counter-demo/versions/${version}/runtime/deploy`,admin,{});throw error;}const runtimePath=kind==='executable'?Object.values(spec.executables)[0].path:spec.docker.path;assert.equal((await fetch(`${base}/games/counter-demo/${version}/${runtimePath}`)).status,404);}
async function play(admin,players,restart){const room=await api('/api/rooms',players[0].token,{gameId:'counter-demo',mode:'duel'});await api(`/api/rooms/${room.id}/join`,players[1].token,{});await api(`/api/rooms/${room.id}/start`,players[0].token,{});let a=await socket(players[0].token,room.id),b=await socket(players[1].token,room.id);let first=await action(a,'one',2);assert.equal(first.state.count,1);assert.equal(first.meta.engine,'counter-v1');assert.equal(first.meta.protocol,'lobby-game/1');assert(!first.states);if(restart){a.ws.close();b.ws.close();await stop();await start();a=await socket(players[0].token,room.id);b=await socket(players[1].token,room.id);first=await action(a,'one',2);assert.equal(first.state.count,1)};await action(b,'two',3);await action(a,'three',4);await wait(()=>a.frames.some(m=>m.type==='recorded'),'trusted result');const result=await api('/api/records/my',players[0].token,undefined,'GET');assert(result.records.some(r=>r.gameId==='counter-demo'));a.ws.close();b.ws.close();}

try{
 await start();const admin=JSON.parse(run('go',['run','./internal/testsupport/cmd/socialseed','-db',db,'-secret',secret,'-admin-email','test-admin@example.com']))[0].token;const players=JSON.parse(run('go',['run','./internal/testsupport/cmd/socialseed','-db',db,'-secret',secret]));
 await publish(admin,'1.0.0','executable');await play(admin,players,true);console.log('PASS new executable game: upload, publish, actions, private views, process restart, deduplication and records');
 if(process.argv.includes('--docker')){await publish(admin,'1.1.0','docker');await play(admin,players,false);console.log('PASS same new game as a packaged Docker image');}
 assert.equal(hash(join(root,'release/lobby-server')),lobbyHash,'lobby binary changed to add a game');console.log('PASS lobby binary unchanged throughout both registrations');
 const isolated=join(temp,'isolated-service');cpSync(resolve(root,'../upside-down-world/service'),isolated,{recursive:true,filter:p=>!p.includes('/build')&&!p.includes('/testdata')});run('go',['build','-mod=vendor','-o',join(temp,'isolated-game'),'.'],isolated);console.log('PASS vendored game service builds without adjacent lobby/SDK sources');
}catch(error){if(containerStarted){const logs=spawnSync('docker',['logs',containerName],{encoding:'utf8'});console.error(logs.stdout,logs.stderr);}throw error;
}finally{for(const ws of sockets)ws.close();await stop();if(networkCreated)run('docker',['network','rm',networkName]);rmSync(temp,{recursive:true,force:true});}
