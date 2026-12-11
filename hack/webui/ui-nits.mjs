import {check} from './cdp.mjs';

export async function uiNits(client) {
 await client.loaded('/runs/a0000000000000000000000000000009','.steps .row');
 const result=await client.evaluate(`(()=>{document.querySelector('.steps [data-key="p2"]').click();const row=document.querySelector('.steps [data-key="p2"]');return {title:row.querySelector('.step-icon').title,status:row.querySelector('.step-icon').getAttribute('aria-label'),reason:screen.logHeader.querySelector('.step-reason')?.textContent||'',rows:document.querySelectorAll('.steps .row').length};})()`);
 check(result.status==='passed'&&!result.title.includes('before patch')&&!result.reason.startsWith('passed before patch'),'step contradicts its final outcome '+JSON.stringify(result));
 check(result.reason.includes('Passed before patch.')&&result.reason.includes('native detail restricted'),'step reason lost historical diagnostic '+JSON.stringify(result));
 return result;
}
