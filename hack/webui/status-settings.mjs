import {check, launch} from './cdp.mjs';
import {noRowScrollbars} from './one-line-rows.mjs';

export async function statusSettings(client) {
 const results=[];
 await client.loaded('/runs','#main');
 await client.evaluate(`localStorage.setItem('oberth.token',${JSON.stringify(client.token)})`);
 const originalTheme=await client.evaluate(`document.documentElement.dataset.theme`);
 try {
  for (const width of [1024,360]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   for (const theme of ['light','dark','mono','color']) {
    await client.evaluate(`localStorage.setItem('oberth.theme',${JSON.stringify(theme)})`);
    await client.loaded('/status','.setting-row');
    await noRowScrollbars(client,{width,theme,path:'/status'});
    const result=await client.evaluate(`(async()=>{
     const status=await (await fetch('/api/status',{headers:{Authorization:'Bearer '+localStorage.getItem('oberth.token')}})).json();
     return {expected:configurationRows(status.settings).map(s=>[s.name,s.value,s.from]), theme:document.documentElement.dataset.theme,
      rows:Array.from(document.querySelectorAll('.effective-settings .setting-row:not(.head)')).map(row=>({cells:Array.from(row.children).map(cell=>cell.textContent),height:row.getBoundingClientRect().height,markerRight:row.children[2].getBoundingClientRect().right,whiteSpace:getComputedStyle(row).whiteSpace,
       values:Array.from(row.children).map(cell=>{
        const style=getComputedStyle(cell),selection=getSelection(),range=document.createRange();range.selectNodeContents(cell);selection.removeAllRanges();selection.addRange(range);
        const selectable=style.userSelect!=='none'&&selection.toString()===cell.textContent;selection.removeAllRanges();
        return {text:cell.textContent,title:cell.title,selectable,overflow:style.overflow,ellipsis:style.textOverflow,whiteSpace:style.whiteSpace};
       })})),
      scroll:document.documentElement.scrollWidth};
    })()`);
    check(result.theme===theme&&result.expected.length>=40,'missing settings or theme');
    check(JSON.stringify(result.expected)===JSON.stringify(result.rows.map(row=>row.cells)),'a setting, full value or origin was lost');
    check(result.scroll<=width,'settings overflow the page');
    check(result.rows.every(row=>row.markerRight<=width),'origin markers are outside the viewport');
    check(result.rows.every(row=>row.height===result.rows[0].height&&row.height<=36&&row.whiteSpace==='nowrap'),'settings rows wrap or have different heights');
    check(result.rows.every(row=>row.values.every(cell=>cell.title===cell.text&&cell.selectable&&cell.overflow==='hidden'&&cell.ellipsis==='ellipsis'&&cell.whiteSpace==='nowrap')),'settings lack ellipsis, full title or selectable full value');
    results.push({width,theme,rows:result.rows.length});
   }
  }
  return results;
 } finally {
  await client.evaluate(`theme(${JSON.stringify(originalTheme)})`);
 }
}

if (process.argv.includes('--standalone')) {
 let client;
 try { client=await launch(); console.log(JSON.stringify(await statusSettings(client))); client.checkFatal(); }
 finally { await client?.close(); }
}
