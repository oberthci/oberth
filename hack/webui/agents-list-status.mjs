import {check} from './cdp.mjs';

export async function agentsListStatus(client) {
 const results=[];
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:900,deviceScaleFactor:1,mobile:false});
 for(const selected of ['*','mirror']) {
  await client.loaded('/status?upstreams='+encodeURIComponent(selected),'.server-facts');await client.evaluate('screen.reading');
  const fact=await client.evaluate(`(()=>{const row=[...document.querySelectorAll('.server-facts .page-fact')].find(n=>n.firstChild.textContent==='Agents online'),value=row.querySelector('.fact-value'),a=value.querySelector('a');return {text:value.textContent,title:value.title,href:a?.getAttribute('href'),count:Number(value.textContent.match(/\\d+/)?.[0])};})()`);
  check(fact.href&&new URL(fact.href,'http://fixture').searchParams.get('upstreams')==='*','Status agents must link to all upstreams '+JSON.stringify({selected,fact}));
  check(fact.text===fact.count+' agents online'&&fact.title===fact.text,'Status must preserve shared agent count text '+JSON.stringify(fact));
  await client.evaluate(`([...document.querySelectorAll('.server-facts .page-fact')].find(n=>n.firstChild.textContent==='Agents online').querySelector('a')).click()`);await client.evaluate('screen.reading');
  const opened=await client.evaluate(`({rows:document.querySelectorAll('.online-agent').length,count:Number(document.querySelector('.agents-heading')?.textContent.match(/\\d+/)?.[0]),scope:new URL(location.href).searchParams.get('upstreams'),picker:document.querySelector('#upstream-toggle').textContent})`);
  check(opened.rows===fact.count&&opened.count===fact.count&&opened.scope==='*'&&opened.picker==='Upstreams: all','Status count and all-scope roster must match '+JSON.stringify({selected,fact,opened}));
  results.push({selected,fact,opened});
 }
 return results;
}
