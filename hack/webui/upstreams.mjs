import {check,deadline} from './cdp.mjs';
import {issueUpstreams} from './issue-upstreams.mjs';
import {hiddenUpstreamDetails} from './upstream-protection.mjs';
import {upstreamMenuProtection} from './upstream-menu-protection.mjs';
import {upstreamRow} from './upstream-row.mjs';

export async function upstreams(client) {
 const row = await upstreamRow(client);
 const value=(expression)=>client.evaluate(expression);
 const ready=()=>deadline('upstream discovery',()=>value(`new Promise(resolve=>{
  const tick=()=>document.querySelector('#upstream-options input[data-key="mirror"]')?resolve():requestAnimationFrame(tick);
  tick();
 })`));
 await client.loaded('/repos?q=is:all','.repos-table .row');
 await ready();
 await value('document.querySelector("#upstream-toggle").click(); document.querySelector("#upstream-options .hrow button:last-child").click(); screen.reading');
 check(await value('!document.querySelector("#upstream-options").hidden && !document.querySelector(".repos-table .row")'),'None keeps the menu open and clears visible repositories');
 await value('document.querySelector("#upstream-options input[data-key=mirror]").click(); screen.reading');
 check(await value("new URLSearchParams(location.search).get('q') === 'is:all' && localStorage.getItem('oberth.upstreams') === '[\"mirror\"]'"),'browser preference must not enter q');
 await client.loaded('/repos?q=upstream:origin','.repos-table .empty');
 check(await value('!document.querySelector(".repos-table .row")'),'typed upstream narrows the browser preference');
 const requests=client.requests.length;
 await client.loaded('/runs','#q');
 await value('screen.reading');
 check(client.requests.slice(requests).some(request=>request.path==='/api/runs'&&new URL(request.url).searchParams.get('upstreams')==='mirror'),'run request must use the browser scope');
 await ready();
 await value('document.querySelector("#upstream-toggle").click(); document.querySelector("#upstream-options .hrow button").click(); screen.reading');
 check(await value("localStorage.getItem('oberth.upstreams')===null"),'All clears the stored subset');
 const binary=process.env.OBERTH_UI_SERVICE_BINARY;
 check(binary,'the upstreams lane needs the service example server');
 const scopedIssue=await issueUpstreams({binary,artifacts:client.artifacts+'/scoped-issue'});
 return {scope:'mirror',row,scopedIssue,details:await hiddenUpstreamDetails(client),menu:await upstreamMenuProtection(client)};
}
