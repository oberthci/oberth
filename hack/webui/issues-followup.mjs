import {check,deadline} from './cdp.mjs';

export async function issuesFollowup(client) {
 await client.loaded('/issues','#q');
 await client.evaluate('screen.reading');
 await deadline('catalog discovery from issues',()=>client.evaluate(`new Promise(resolve=>{
  const ready=()=>document.querySelector('#upstream-options input')?resolve():requestAnimationFrame(ready);
  ready();
 })`));
 const before=client.requests.filter(request=>request.path==='/api/repos'&&new URL(request.url).searchParams.has('names_only')).length;
 await client.evaluate(`(async()=>{await navigate('/repos');await screen.reading;await navigate('/issues');await screen.reading;})()`);
 const after=client.requests.filter(request=>request.path==='/api/repos'&&new URL(request.url).searchParams.has('names_only')).length;
 check(before===1&&after===1,'list navigation reuses a discovered upstream catalog');
 return {before,after};
}
