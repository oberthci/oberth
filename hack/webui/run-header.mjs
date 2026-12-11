import {check} from './cdp.mjs';

export async function runHeader(client) {
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:900,deviceScaleFactor:1,mobile:false});
 await client.loaded('/runs/22222222','.run-facts');
 const facts=await client.evaluate(`(()=>{const header=document.querySelector('.run-head'),commit=header.querySelector('.run-commit b');return {repo:header.querySelector('.run-repo').getAttribute('href'),ref:header.querySelector('.run-branch').getAttribute('href'),commit:commit.textContent,title:commit.title,facts:header.querySelectorAll('.run-facts').length,detail:header.querySelectorAll('details').length};})()`);
 check(facts.repo.startsWith('/runs?repo=origin%2Fteam%2Fapi')&&facts.ref.startsWith('/runs?repo=origin%2Fteam%2Fapi&ref=refs%2Fheads%2Ffix-login'),'run header links lost scope '+JSON.stringify(facts));
 check(facts.commit==='1234567890ab'&&facts.title==='1234567890abcdef1234567890abcdef12345678'&&facts.facts===1&&!facts.detail,'run facts lost their one home '+JSON.stringify(facts));
 await client.evaluate(`document.querySelector('.run-branch').click()`);
 const branch=await client.evaluate(`(async()=>{await screen.reading;return {path:location.pathname,repo:new URLSearchParams(location.search).get('repo'),ref:new URLSearchParams(location.search).get('ref')};})()`);
 check(branch.path==='/runs'&&branch.repo==='origin/team/api'&&branch.ref==='refs/heads/fix-login','run branch link did not select branch runs '+JSON.stringify(branch));
 return {facts,branch};
}
