import assert from 'node:assert/strict';
import {step} from './cdp.mjs';
import {designWebData,designWebFixture} from './design-web.mjs';

export async function issueHolder(client) {
 step('Layout A keeps Agent facts in their own column');
 const fixture=designWebData();
 const agent='agent-'.repeat(4), host='runner-'.repeat(5)+'node1';
 const active=fixture.lists.issues.issues[0], past=fixture.lists.issues.issues.find(issue=>issue.view==='closed');
 Object.assign(active.lock,{agent,host});
 Object.assign(past.last_worker,{agent,host});
 const source='('+designWebFixture+')('+JSON.stringify(fixture)+')';
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source});
 try {
  for (const width of [390,1480]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:844,deviceScaleFactor:1,mobile:false});
   for (const [view,label,issue] of [['open','Agent',active],['in-progress','Agent',active],['closed','Last agent',past]]) {
    await client.loaded('/issues?q=is:'+view,'.issues-table a.row');
    const read=await client.evaluate(`(() => {
     const table=document.querySelector('.issues-table');
     const column=[...table.querySelector('.thead').children].findIndex(cell=>cell.textContent===${JSON.stringify(label)});
     const row=table.querySelector('[data-key="${issue.id}"]');
     const cell=row?.children[column]?.firstElementChild;
     return {title:cell?.title, display:cell?.textContent, column, height:row?.getBoundingClientRect().height,
      overflow:document.documentElement.scrollWidth>innerWidth};
    })()`);
    assert.ok(read.column>=0,'Agent must have its own list column');
    assert.equal(read.title,agent+'@'+host,'Agent disclosure retains the full identity');
    assert.equal(read.display,read.title);
    assert.equal(read.height,37,'Agent text keeps the row on one line');
    assert.equal(read.overflow,false,'Agent text must fit the table scroller');
   }
  }
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
}
