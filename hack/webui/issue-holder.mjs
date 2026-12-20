import assert from 'node:assert/strict';
import {step} from './cdp.mjs';
import {designWebData,designWebInjection} from './design-web.mjs';

export async function issueHolder(client) {
 step('Layout A keeps Agent facts in their own column');
 const fixture=designWebData();
 const agent='agent-'.repeat(4), host='runner-'.repeat(5)+'node1';
 const active=fixture.lists.issues.issues[0], past=fixture.lists.issues.issues.find(issue=>issue.view==='closed');
 const repo = "origin/team/harbor-indexer16";
 Object.assign(active,{agent,host,repo});
 past.closed_by=agent+"@"+host;
 past.repo=repo;
 const source=designWebInjection(fixture);
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source});
 try {
  for (const width of [390,1280,1480]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:844,deviceScaleFactor:1,mobile:false});
   for (const [view,label,issue] of [['open','Agent',active],['in-progress','Agent',active],['closed','Closed by',past]]) {
    await client.loaded('/issues?q=is:'+view,'.issues-table a.row');
    const read=await client.evaluate(`(() => {
     const table=document.querySelector('.issues-table');
     const column=[...table.querySelector('.thead').children].findIndex(cell=>cell.textContent===${JSON.stringify(label)});
     const row=table.querySelector('[data-key="${issue.id}"]');
     const cell=row?.children[column]?.firstElementChild;
     const repo=row?.children[2]?.firstElementChild;
     const prefix=repo?.firstElementChild, suffix=repo?.lastElementChild;
     return {title:cell?.title, display:cell?.textContent, column, height:row?.getBoundingClientRect().height,
      repo:prefix?.textContent, repoTitle:repo?.title, repoFits:prefix?.scrollWidth===prefix?.clientWidth,
      suffix:suffix && JSON.parse(getComputedStyle(suffix,'::after').content),
      overflow:document.documentElement.scrollWidth>innerWidth};
    })()`);
    assert.ok(read.column>=0,'Agent must have its own list column');
    assert.equal(read.title,agent+'@'+host,'Agent disclosure retains the full identity');
    assert.equal(read.display,read.title);
    assert.equal(read.height,37,'Agent text keeps the row on one line');
    assert.equal(read.repo,repo.split('/').at(-1));
    assert.equal(read.repoTitle,repo);
    assert.equal(read.repoFits,width===1480,'16-character repository name is full on the wide card');
    assert.equal(read.suffix,width===1480?'':'er16','compact repository keeps the distinguishing tail');
    assert.equal(read.overflow,false,'Agent text must fit the table scroller');
   }
  }
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
}
