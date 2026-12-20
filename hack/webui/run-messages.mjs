import {check} from './cdp.mjs';
import {designWebData,designWebFixture} from './design-web.mjs';
import {runHoldResultProtection} from './run-detail-protection.mjs';

export async function runMessages(client) {
 await runHoldResultProtection(client);
 const fixture=designWebData();
 const message='An authored reason & branch: <build> '+ 'with more detail '.repeat(20);
 fixture.lists.runs.runs[1].message=message;
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:'('+designWebFixture+')('+JSON.stringify(fixture)+')'});
 try {
  for(const width of [390,1480]){
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/runs','.runs-table a.row');
   const shown=await client.evaluate(`(()=>{
    const rows=document.querySelectorAll('.runs-table a.row'),cell=rows[1].querySelector('.cell:last-child .ell');
    return {text:cell.textContent,title:cell.title,markup:!!cell.querySelector('build'),font:getComputedStyle(cell).fontSize,
     patched:rows[0].querySelector('.badge').title};
   })()`);
   check(shown.text===message&&shown.title===message&&!shown.markup&&shown.font==='13px','run message remains whole for disclosure and uses the list font');
   check(shown.patched==='Patched and resumed: passed, but not evidence','a patched pass is visible and qualified');
  }
  return {viewports:2};
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
}
