import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';

export async function uiNits(client) {
 const results=[];
 for(const width of [1280,360]) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:950,deviceScaleFactor:1,mobile:false});
  await client.loaded('/runs/a0000000000000000000000000000009','.steps .row');
  await client.evaluate(`document.querySelector('.steps [data-key="p2"]').click()`);
  const result=await client.evaluate(`(()=>{
   const row=document.querySelector('.steps [data-key="p2"]');
   const detail=screen.logHeader.querySelector('details');detail.open=true;
   return {row:row.textContent,state:row.querySelector('.state').textContent.trim(),title:row.querySelector('.state').title,
    assist:row.querySelector('.assist-mark').getAttribute('aria-label'),height:row.getBoundingClientRect().height,nowrap:getComputedStyle(row).whiteSpace,
    rails:document.querySelectorAll('.parallel-rail').length,detail:detail.textContent,reason:screen.logHeader.querySelector('.step-reason')?.textContent||'',
    overflow:document.documentElement.scrollWidth>innerWidth};
  })()`);
  check(result.state==='passed'&&result.assist==='assist: fixed'&&!result.row.includes('before patch')&&!result.title.includes('before patch')&&!result.reason.includes('before patch'),'parallel step contradicts final outcome '+JSON.stringify({width,result}));
  check(result.detail.includes('Passed before patch.')&&result.detail.includes('native detail restricted'),'step detail lost historical fact '+JSON.stringify({width,result}));
  check(result.rails===1&&result.height===37&&result.nowrap==='nowrap'&&!result.overflow,'parallel step no longer fits one line '+JSON.stringify({width,result}));
  const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
  await writeFile(client.artifacts+'/ui-nits-step-'+width+'.png',Buffer.from(shot.data,'base64'));
  results.push({width,...result});
 }
 return results;
}
