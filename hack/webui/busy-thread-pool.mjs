import {spawnSync} from 'node:child_process';
import {closeSync,openSync,rmSync} from 'node:fs';
import {open} from 'node:fs/promises';
import {check} from './cdp.mjs';

// Node runs file and zlib work on a small shared thread pool. A page load must not
// wait for it (#2601): hold every pool thread, then load a page within the ordinary
// deadline. Opening a FIFO that has no writer holds one thread and uses no CPU.
export async function busyThreadPool(client) {
 const fifo=client.artifacts+'/busy-thread-pool',deadline=5000;
 rmSync(fifo,{force:true});
 const made=spawnSync('mkfifo',[fifo],{encoding:'utf8'});
 check(made.status===0,'mkfifo failed: '+(made.stderr||made.error));
 const readers=Array.from({length:Number(process.env.UV_THREADPOOL_SIZE)||4},()=>open(fifo,'r'));
 let released;
 // A read-write open does not wait, and it lets every waiting reader open.
 const release=()=>released||=(async()=>{
  const writer=openSync(fifo,'r+');
  try {for(const reader of await Promise.all(readers))await reader.close();}
  finally {closeSync(writer);rmSync(fifo,{force:true});}
 })();
 // A second after the load deadline the pool is freed, so a held load reports its page instead of hanging.
 const timer=setTimeout(release,deadline+1000);
 try {await client.loaded('/status','.server-facts',deadline);}
 finally {clearTimeout(timer);await release();}
}
