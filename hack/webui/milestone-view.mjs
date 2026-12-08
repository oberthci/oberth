import {writeFile} from 'node:fs/promises';
import {check, step, deadline} from './cdp.mjs';
import {workspaceFixture, workspaceInjection} from './workspace-fixture.mjs';

export async function milestoneView(client) {
 const fixture = workspaceFixture(), counts = {open: 0, closed: 2}, updated_at = '2026-11-16T20:20:00Z';
 fixture.milestones = [{id: 7, title: 'Release <ready>', state: 'open', kind: 'milestone', updated_at, counts},
  {id: 8, title: 'Next release', state: 'open', kind: 'milestone', updated_at, counts: {open: 1, closed: 0}},
  {id: 9, title: 'Child', milestone: 7, state: 'open', kind: 'milestone', updated_at, counts: {open: 0, closed: 0}}];
 fixture.issues = fixture.issues.slice(0, 3).map((issue, i) => ({...issue, milestone: i < 2 ? 7 : 8, state: i < 2 ? 'closed' : 'open'}));
 fixture.counts = {open: 1, closed: 2}; fixture.unassigned = {open: 0, closed: 0};
 const injection = await client.cdp('Page.addScriptToEvaluateOnNewDocument', {source: `window.alert=()=>{};window.confirm=()=>true;window.prompt=()=>null;` + workspaceInjection(fixture)});
 const results = [];
 const load = path => client.loaded(path, '.milestones .milestone-row');
 const metrics = () => client.evaluate(`({title:document.querySelector('.workspace-top h1').textContent,
  chip:document.querySelector('.chip[aria-current="true"]').textContent,
  issues:[...document.querySelectorAll('.issues a.row')].map(row=>row.dataset.key),
  groups:document.querySelectorAll('.issue-group').length,search:location.search})`);
 try {
  await client.cdp('Emulation.setDeviceMetricsOverride', {width:1600,height:1000,deviceScaleFactor:1,mobile:false});
  step('1 select finished milestone');
  await load('/issues');
  await deadline('select finished milestone', () => client.evaluate(`new Promise(resolve=>{
   const observer=new MutationObserver(()=>{if(document.querySelector('.milestone-row[aria-current="true"][href*="milestone=7"]')){observer.disconnect();resolve();}});
   observer.observe(document.querySelector('main'),{subtree:true,childList:true});
   document.querySelector('.milestone-row[href*="milestone=7"]').click();
  })`));
  const selected = await metrics();
  check(selected.chip === 'closed 2' && selected.issues.length === 2 && new URLSearchParams(selected.search).get('state') === 'closed', 'finished milestone did not select closed issues');
  results.push({point:1,...selected});
  const selectedCapture = await client.cdp('Page.captureScreenshot', {format:'png'});
  await writeFile(client.artifacts + '/MSVIEW-selected.png', Buffer.from(selectedCapture.data, 'base64'));

  await deadline('select closed milestone without progress', () => client.evaluate(`new Promise(resolve=>{
   const old=document.querySelector('.milestones').firstChild;
   const observer=new MutationObserver(()=>{if(document.querySelector('.milestones').firstChild!==old){observer.disconnect();resolve();}});
   observer.observe(document.querySelector('main'),{subtree:true,childList:true});
   workspaceData.milestones[0].state='closed';delete workspaceData.milestones[0].counts;
   history.replaceState(null,'','/issues?milestone=7');
   [...document.querySelectorAll('button')].find(button=>button.textContent==='Reload').click();
  })`));
  const withoutProgress = await metrics();
  check(withoutProgress.chip === 'closed 2' && withoutProgress.issues.length === 2, 'closed milestone without progress did not select closed issues');

  step('2 milestone page title');
  await load('/issues?milestone=7&state=closed');
  check((await metrics()).title === 'Release <ready>', 'milestone title missing');
  for (const path of ['/issues', '/issues?unassigned=true', '/issues?kind=milestone&state=closed']) {
   await load(path); check((await metrics()).title === 'Issues', 'special view title changed');
  }
  results.push({point:2,title:true});

  step('3 no selected milestone group header');
  await load('/issues?milestone=7&state=closed');
  check((await metrics()).groups === 0, 'selected milestone repeats group header');
  await load('/issues'); check((await metrics()).groups > 0, 'broad view lost grouping');
  results.push({point:3,groups:true});

  step('4 no redundant CLOSED column');
  const header = await client.evaluate(`document.querySelector('.milestones .head').textContent`);
  check(header === 'MILESTONES', 'redundant CLOSED milestone column');
  results.push({point:4,header});

  step('5 pinned quieter filters and one-line rows');
  for (const width of [1600,1340,1339,430,320]) {
   await client.cdp('Emulation.setDeviceMetricsOverride', {width,height:1000,deviceScaleFactor:1,mobile:false});
   for (const palette of ['light','dark','mono','color']) {
    const layout = await client.evaluate(`(() => {
     theme(${JSON.stringify(palette)});
     const rows=[...document.querySelectorAll('.milestone-row')], names=rows.map(row=>row.firstElementChild.textContent),
      filters=rows.slice(0,3).map(row=>({color:getComputedStyle(row).color,background:getComputedStyle(row).backgroundColor})),
      named=getComputedStyle(rows[3]), picker=[...document.querySelector('.milestone-picker').options].map(option=>option.textContent);
     return {names,picker,filters,named:{color:named.color,background:named.backgroundColor,border:named.borderTopWidth},
      heights:rows.map(row=>row.getBoundingClientRect().height),sidebar:rows[0].checkVisibility(),
      overflow:document.documentElement.scrollWidth>innerWidth};
    })()`);
    check(layout.names.slice(0,3).join('|') === 'All open issues|No milestone|Closed milestones' && layout.picker.slice(0,3).join('|') === layout.names.slice(0,3).join('|'), 'special filters are not pinned');
    check(layout.filters.every(style=>style.color !== layout.named.color && style.background !== layout.named.background) && layout.named.border === '1px', 'special filters lack quieter style or divider');
    check(!layout.overflow && (!layout.sidebar || layout.heights.every(height=>height === 37)), 'milestone rows wrap or overflow');
    results.push({point:5,width,palette});
   }
  }
  await client.cdp('Emulation.setDeviceMetricsOverride', {width:1600,height:1000,deviceScaleFactor:1,mobile:false});
  await client.evaluate(`theme('auto')`);

  step('6 closed state moves finished milestone');
  await load('/issues?milestone=7&state=closed');
  check(await client.evaluate(`Boolean(document.querySelector('.milestone-row[href*="milestone=7"]'))`), 'open finished milestone disappeared');
  await deadline('refresh closed milestone', () => client.evaluate(`new Promise(resolve=>{
   const old=document.querySelector('.milestones').firstChild;
   const observer=new MutationObserver(()=>{if(document.querySelector('.milestones').firstChild!==old){observer.disconnect();resolve();}});
   observer.observe(document.querySelector('main'),{subtree:true,childList:true});
   workspaceData.milestones[0].state='closed';
   delete workspaceData.milestones[0].counts;
   [...document.querySelectorAll('button')].find(button=>button.textContent==='Reload').click();
  })`));
  check(await client.evaluate(`!document.querySelector('.milestone-row[href*="milestone=7"]')`), 'closed milestone remains among named choices');
  check(await client.evaluate(`JSON.stringify([...document.querySelectorAll('.milestone-row')].slice(3).map(row=>row.firstElementChild.textContent))===JSON.stringify(['Child','Next release'])`), 'closed parent reordered open sidebar milestones');
  // The stub supplies the same existing state to the ordinary closed-milestone list.
  await deadline('select closed milestones', () => client.evaluate(`new Promise(resolve=>{
   const observer=new MutationObserver(()=>{if(document.querySelector('.issues a.row[data-key="7"]')){observer.disconnect();resolve();}});
   observer.observe(document.querySelector('main'),{subtree:true,childList:true});
   [...document.querySelectorAll('.milestone-row')].find(row=>row.firstElementChild.textContent==='Closed milestones').click();
  })`));
  check((await metrics()).issues.join() === '7', 'closed milestone missing from closed list');
  results.push({point:6,closed:true});
  const capture = await client.cdp('Page.captureScreenshot', {format:'png'});
  await writeFile(client.artifacts + '/MSVIEW-closed.png', Buffer.from(capture.data, 'base64'));
  // Long names preserve a single heading line and its full tooltip on small screens.
  await load('/issues?milestone=7&state=closed');
  await deadline('refresh long milestone title', () => client.evaluate(`new Promise(resolve=>{
   const observer=new MutationObserver(()=>{if(document.querySelector('.workspace-top h1').textContent==='Milestone '.repeat(30)){observer.disconnect();resolve();}});
   observer.observe(document.querySelector('main'),{subtree:true,childList:true});
   workspaceData.milestones[0].title='Milestone '.repeat(30);
   [...document.querySelectorAll('button')].find(button=>button.textContent==='Reload').click();
  })`));
  await client.cdp('Emulation.setDeviceMetricsOverride', {width:320,height:1000,deviceScaleFactor:1,mobile:false});
  check(await client.evaluate(`(() => {const title=document.querySelector('.workspace-top h1');return getComputedStyle(title).whiteSpace==='nowrap'&&title.getBoundingClientRect().height===30&&title.title===title.textContent&&document.documentElement.scrollWidth<=innerWidth})()`), 'long milestone title wraps or overflows');
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument', {identifier:injection.identifier});
  await client.cdp('Emulation.setDeviceMetricsOverride', {width:1280,height:900,deviceScaleFactor:1,mobile:false});
 }
 return results;
}
