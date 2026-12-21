import { readFileSync,writeFileSync,mkdtempSync,openSync,writeSync,closeSync,rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { openAsBlob } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';
import assert from 'node:assert/strict';
const here=fileURLToPath(new URL('.',import.meta.url));
if(!process.argv[2]){
 const dir=mkdtempSync(tmpdir()+'/tl-');
 try{
 for(const kind of ['text','json'])for(const mb of [1,10,50,100]){
 const path=dir+'/input.log',fd=openSync(path,'w');
 for(let i=0;i<mb*1000;i++){
 const start=kind==='text'?'[INFO] instance='+i+' token=FAKE_CANARY ': '{"@level":"info","data":{"token":"FAKE_CANARY"},"@message":"instance='+i+' ';
 const end=kind==='text'?'\n':'"}\n';
 writeSync(fd,start.padEnd(1000-end.length,'x')+end);
 }
 closeSync(fd);
 for(let run=1;run<=3;run++){
 const p=spawnSync(process.execPath,['--disable-warning=ExperimentalWarning',here+'kt2-load.mjs',path,kind,mb,run],{encoding:'utf8'});
 if(p.status!==0)throw Error(p.stderr);
 process.stdout.write(p.stdout);
 }
 }
 }finally{rmSync(dir,{recursive:true,force:true})}
}else{
 const [path,kind,mb,run]=process.argv.slice(2);
 const worker=readFileSync(here+'../frontend/src/prepare.worker.ts','utf8').replace('"./log"',JSON.stringify(new URL('../frontend/src/log.ts',import.meta.url).href));
 let reply;
 globalThis.self={postMessage:r=>reply=r};
 await import('data:text/javascript;base64,'+Buffer.from(stripTypeScriptTypes(worker)).toString('base64'));
 const data=await openAsBlob(path);
 const t=performance.now();
 await self.onmessage({data});
 const ms=performance.now()-t,rss=process.resourceUsage().maxRSS;
 assert.ok(reply.result,reply.error);
 let count=0,tail='';
 for await(const chunk of reply.result.stream()){
 const str=tail+Buffer.from(chunk).toString();
 assert.ok(!str.includes('FAKE_CANARY'));
 count+=Buffer.from(chunk).toString().split('\n').length-1;
 tail=str.slice(-12);
 }
 assert.equal(count,mb*1000);
 console.log([kind,mb,run,ms.toFixed(2),(rss/1024).toFixed(2),count].join(','));
}
