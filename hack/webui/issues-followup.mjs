import {check,deadline} from './cdp.mjs';

export async function issuesFollowup(client) {
 // CI shards share one browser: stop the previous lane's page and count from here.
 await client.evaluate('screen?.controller?.abort()');
 const mark=client.requests.length,catalogReads=()=>client.requests.slice(mark).filter(request=>request.path==='/api/repos'&&new URL(request.url).searchParams.has('names_only')).length;
 await client.loaded('/issues','#q');
 await client.evaluate('screen.reading');
 await deadline('catalog discovery from issues',()=>client.evaluate(`new Promise(resolve=>{
  const ready=()=>document.querySelector('#upstream-options input')?resolve():requestAnimationFrame(ready);
  ready();
 })`));
 const before=catalogReads();
 await client.evaluate(`(async()=>{await navigate('/repos');await screen.reading;await navigate('/issues');await screen.reading;})()`);
 const after=catalogReads();
 check(before===1&&after===1,'list navigation reuses a discovered upstream catalog '+JSON.stringify({before,after}));
 return {before,after};
}
