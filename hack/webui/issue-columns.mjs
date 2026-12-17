import {readFile,writeFile} from 'node:fs/promises';
import {check, step} from './cdp.mjs';
import {workspaceFixture, workspaceInjection} from './workspace-fixture.mjs';
import {issueTitleFixture} from './issue-title-fixture.mjs';
import {applyFontSet} from './font-sets.mjs';
import {shortTitle} from './short-title.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';

const titleRelease=JSON.parse(await readFile(new URL('./issue-title-release.json',import.meta.url),'utf8'));

export async function issueColumns(client) {
 await shortTitle(client);
 await issueTitleRoom(client);
 for(const gutter of [15,17])await issueProductionTitleFloor(client,{gutter,keys:['blocked dark 1100','blocked dark 1200']});
 await issueProductionTitleFloor(client);
 await issuePhoneFacts(client);
 await issueLabelRoom(client);
 await issueRepositoryRoom(client);
 await widerIssueColumns(client);
 step('issue column alignment and empty cells');
 const fixture = workspaceFixture();
 fixture.issues = fixture.issues.slice(0, 8).map((issue, i) => ({...issue, state: 'open',
  repo: i & 4 ? 'github/team/widget' : '', upstream: 'github',
  lock: i & 2 ? {...issue.lock, agent:'agent-b',host: 'builder', account: i & 1 ? 'dev*@ex*.com' : ''} : null}));
 const injection = await client.cdp('Page.addScriptToEvaluateOnNewDocument', {source: workspaceInjection(fixture)});
 const results = [];
 try {
  for (const width of [1920,1600,1580,1579,1340,1339,920,919,820,819,680,679,520,519,411,410,430,360,320]) {
   await client.cdp('Emulation.setDeviceMetricsOverride', {width,height:1000,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?view=all', '.issues a.row');
   for (const theme of ['light','dark']) {
    const metrics = await client.evaluate(`(() => {
     theme(${JSON.stringify(theme)});
     const cells = row => [...row.children].map(cell => {
      const style = getComputedStyle(cell), rect = cell.getBoundingClientRect();
      return {text:cell.textContent,classes:cell.className,visible:cell.checkVisibility(),left:rect.left,right:rect.right,
       align:style.textAlign,color:style.color,font:style.font,spacing:style.letterSpacing,space:style.whiteSpace};
     });
     return {header:cells(document.querySelector('.issues .head')), rows:[...document.querySelectorAll('.issues a.row')].map(row => ({cells:cells(row),height:row.getBoundingClientRect().height})),overflow:document.documentElement.scrollWidth>innerWidth};
    })()`);
    const context = JSON.stringify({width,theme,...metrics});
    check(metrics.header.map(cell => cell.text).join('|') === '#|Issue|Repo|Status|Agent|Last activity', 'issue headers wrong ' + context);
    check(metrics.header.every(cell => cell.classes.split(' ')[0] === 'column-heading' && cell.color === metrics.header[0].color && cell.font === metrics.header[0].font && cell.spacing === metrics.header[0].spacing), 'issue header styles differ ' + context);
    check(metrics.rows.length === 8 && metrics.rows.every(row => row.cells.length === metrics.header.length), 'issue cells shifted ' + context);
    check(metrics.rows.every(row => row.height === 37 && row.cells.every(cell => cell.space === 'nowrap')), 'issue rows wrapped ' + context);
    check(!metrics.overflow, 'issue page overflow ' + context);
    for (const row of metrics.rows) {
     // Grouping preserves this fixture's source order within its milestones.
     const id = Number(row.cells[0].text.slice(1)), index = fixture.issues.findIndex(issue => issue.id === id);
     check(row.cells[2].text === (index & 4 ? 'widget' : '—') && (index & 2 ? row.cells[4].text.startsWith('agent-b@builder · ') : row.cells[4].text === '—'), 'issue empty value or repo wrong ' + context);
     check(row.cells.every((cell, j) => cell.align === metrics.header[j].align && cell.align === (j === 5 ? 'right' : 'left')), 'issue text alignment differs ' + context);
     if (width >= 680) check(row.cells.every((cell, j) => cell.visible === metrics.header[j].visible && (!cell.visible || Math.abs(cell.left - metrics.header[j].left) < .5 && Math.abs(cell.right - metrics.header[j].right) < .5)), 'issue header/row columns differ ' + context);
     check(row.cells[2].visible === (width >= 1200), 'issue responsive column hiding wrong ' + context);
    }
    results.push({width,theme,rows:metrics.rows.length});
   }
   if ([1600,819,430].includes(width)) {
    const capture = await client.cdp('Page.captureScreenshot', {format:'png'});
    await writeFile(client.artifacts + '/UICOL-' + width + '.png', Buffer.from(capture.data, 'base64'));
   }
  }
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument', {identifier:injection.identifier});
  await client.evaluate(`theme('dark')`);
  await client.cdp('Emulation.setDeviceMetricsOverride', {width:1280,height:900,deviceScaleFactor:1,mobile:false});
 }
 return results;
}

async function widerIssueColumns(client) {
 // Use the ordinary server data too: long fixtures hide these columns everywhere.
 for(const length of [4,5,6,7]) {
 const fixture=workspaceFixture();fixture.issues.forEach(issue=>{issue.repo='origin/team/'+'repository-'.repeat(4);if(issue.lock)issue.lock.agent='worker-'.repeat(length);});
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
 try {
 await client.loaded('/issues?view=all','.issues a.row');await client.evaluate('screen.reading');
 for(const palette of ['dark','light']) {
  let previous=[];
  for(const width of [1100,1150,1200,1280,1339,1340,1410,1439,1440,1600,1920]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   const columns=await client.evaluate(`(()=>{theme(${JSON.stringify(palette)});fitTabs(main);return [...document.querySelector('.issues a.row').children].filter(n=>n.checkVisibility()).map(n=>n.classList[0]);})()`);
   // Repo joins at 1200px and the sidebar grows at 1340px; each range is compared on its own.
   if([1200,1340].includes(width))previous=[];
   check(previous.every(column=>columns.includes(column)),'wider issue list must retain its visible columns '+JSON.stringify({length,palette,width,previous,columns}));
   previous=columns;
  }
 }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 }
}

async function issueLabelRoom(client) {
 const fixture=workspaceFixture(),title='[cart][api] The delivery calendar service uses one time zone for each region it serves';
 fixture.issues=fixture.issues.slice(0,4).map((issue,i)=>({...issue,state:'open',title,repo:'origin/team/storefront-price',labels:[['bug'],['p1'],[],[]][i],lock:null,delivery:'none',work_status:i===3?'waiting':'',waiting_reason:'waits for the price update in June'}));
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
 try {
  await client.loaded('/issues?view=all','.issues a.row');await client.evaluate('screen.reading');
  for(const width of [1200,1280,1340,1600,1920])for(const palette of ['dark','light']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   const facts=await client.evaluate(`(()=>{theme(${JSON.stringify(palette)});fitTabs(main);const zero=document.createElement('canvas').getContext('2d');return [...document.querySelectorAll('.issues a.row')].map(row=>{
    const title=row.querySelector('.title'),box=row.querySelector('.labels').getBoundingClientRect(),place=row.querySelector('.place');zero.font=getComputedStyle(place).font;
    return {title:title.clientWidth,cut:title.scrollWidth>title.clientWidth,status:row.querySelector('.state').checkVisibility(),place:place.clientWidth,short:6*zero.measureText('0').width+1,labels:[...row.querySelectorAll('.issue-label')].map(n=>{const b=n.getBoundingClientRect();return n.checkVisibility()&&b.width>0&&b.left>=box.left-.5&&b.right<=box.right+.5&&b.bottom<=box.bottom+.5;})};});})()`),context=JSON.stringify({width,palette,facts});
   if(width>=1600)check(facts[0].labels.length===1&&facts[1].labels.length===1&&facts.every(row=>row.labels.every(Boolean)),'labels must stay beside a long title '+context);
   if(width<1440)check(facts.some(row=>row.cut)&&facts.every(row=>row.place<=row.short),'repository names must not cut issue titles below 1440px '+context);
   if(width!==1200&&width!==1340)check(facts.every(row=>row.status),'a blocked reason must not hide the Status column '+context);
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}

async function issueRepositoryRoom(client) {
 const fixture=workspaceFixture();fixture.issues=fixture.issues.slice(0,3).map((issue,i)=>({...issue,state:'open',title:'Fix the build',repo:'origin/team/'+['oberth','website','storefront-price'][i],labels:[],lock:null}));
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
 try {
  await client.loaded('/issues?view=all','.issues a.row');await client.evaluate('screen.reading');
  for(const width of [1440,1600,1920])for(const palette of ['dark','light']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   const names=await client.evaluate(`(()=>{theme(${JSON.stringify(palette)});fitTabs(main);return [...document.querySelectorAll('.issues a.row > .place')].map(n=>({text:n.textContent,visible:n.checkVisibility(),width:n.clientWidth,scroll:n.scrollWidth}));})()`);
   check(names.length===3&&names.every(n=>n.visible&&n.scroll<=n.width),'repository names must stay whole when the list fits '+JSON.stringify({width,palette,names}));
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}

export async function issueTitleRoom(client) {
 const fixture=workspaceFixture();
 fixture.issues=fixture.issues.slice(0,4).map(issue=>({...issue,title:'An issue title that uses the available space beside it '.repeat(4),labels:[],work_status:'',waiting_reason:'',delivery:'',released_in:''}));
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)}),results=[];
 try {
  await client.loaded('/issues?view=all','.issues a.row');await client.evaluate('screen.reading');
  for(const width of [1920,1440,1100,375,320])for(const palette of ['dark','light']){
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   const rows=await client.evaluate(`(()=>{theme(${JSON.stringify(palette)});fitTabs(main);return [...document.querySelectorAll('.issues a.row')].map(row=>{const cell=row.querySelector('.issue-title'),title=cell.querySelector('.title');return {gap:cell.getBoundingClientRect().left-row.querySelector('.issue-id').getBoundingClientRect().right,available:cell.clientWidth-(cell.querySelector(".issue-milestones")?.getBoundingClientRect().width||0)-(cell.querySelector(".issue-milestones")?4:0),title:title.getBoundingClientRect().width,height:row.getBoundingClientRect().height,overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth};});})()`);
   check(rows.every(row=>!row.overflow&&row.height===37&&row.title>=row.available-1),'issue title must use its available column '+JSON.stringify({width,palette,rows}));
   if(width>=360)check(rows.every(row=>row.gap>=3),'issue number must stay apart from its title '+JSON.stringify({width,palette,rows}));
   results.push({width,palette,rows});
   if(palette==='dark'&&[1440,320].includes(width)){const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/issue-title-'+width+'.png',Buffer.from(shot.data,'base64'));}
  }
  await writeFile(client.artifacts+'/issue-title-room.json',JSON.stringify(results,null,2)+'\n');
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 return results;
}


// v0.30.48 shows these on every phone: who works on an issue, and this many title characters beside a 30-character reason.
async function issuePhoneFacts(client) {
 const fixture=issueTitleFixture(workspaceFixture),reason='waits for shop 1.0.373 in June',floor={400:20,414:21,430:23};
 for(const issue of fixture.issues)if(issue.work_status==='waiting')issue.waiting_reason=reason;
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
 try {
  for(const view of ['working','blocked']) {
   await client.loaded('/issues?view='+view,'.issues a.row');await client.evaluate('screen.reading');
   for(const width of view==='working'?[320,360,375,390,414]:Object.keys(floor).map(Number))for(const palette of ['dark','light']) {
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
    const rows=await client.evaluate(`(()=>{theme(${JSON.stringify(palette)});fitTabs(main);const ruler=document.createElement('canvas').getContext('2d');return [...document.querySelectorAll('.issues a.row')].map(row=>{const title=row.querySelector('.title');ruler.font=getComputedStyle(title).font;return {agent:row.querySelector('.agent').checkVisibility(),room:title.clientWidth,needs:ruler.measureText(title.textContent.slice(0,${floor[width]||0})+'…').width,gap:title.getBoundingClientRect().left-row.querySelector('.issue-id').getBoundingClientRect().right,height:row.getBoundingClientRect().height};});})()`),context=JSON.stringify({view,width,palette,rows});
    check(rows.length>0&&rows.every(row=>row.height===37&&(width<360||row.gap>=3)),'phone issue rows must stay one readable line '+context);
    if(view==='working')check(rows.every(row=>row.agent),'Agent must stay on phones where v0.30.48 shows it '+context);
    else {
     check(rows.every(row=>row.room+1>=row.needs),'issue titles must keep their room beside a blocked reason '+context);
     check(await client.evaluate(`[...document.querySelectorAll('.issues .issue-milestones')].every(n=>n.clientWidth===0||n.scrollWidth<=n.clientWidth)`),'ordinary milestone IDs beside reasons are whole or yield their room');
    }
   }
  }
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}

export async function issueProductionTitleFloor(client,{gutter,keys}={}) {
 const fixture=issueTitleFixture(workspaceFixture);for(const issue of fixture.issues)delete issue.waiting_reason;
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)}),results=[];
 try {
  for(const [font,cases] of Object.entries(titleRelease.fonts))for(const view of ['all','blocked','review']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width:1920,height:1000,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?view='+view,'.issues a.row');await client.evaluate('screen.reading');await applyFontSet(client,font);
   if(gutter)await classicScrollbar(client,gutter);
   for(const [key,floor] of Object.entries(cases)) {
    const [scope,palette,rawWidth]=key.split(' ');if(scope!==view||keys&&!keys.includes(key))continue;const width=Number(rawWidth);
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
    const facts=await client.evaluate(`(async()=>{
     theme(${JSON.stringify(palette)});await document.fonts.ready;await new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)));
     const measure=document.createElement('canvas').getContext('2d');
     const rows=[...document.querySelectorAll('.issues a.row')].map(row=>{
      const title=row.querySelector('.title'),box=title.getBoundingClientRect(),node=title.firstChild,range=document.createRange();measure.font=getComputedStyle(title).font;
      const limit=box.right-(title.scrollWidth>title.clientWidth?measure.measureText('…').width:0)+.6;let characters=0;
      for(let i=0;i<node.length;i++){range.setStart(node,i);range.setEnd(node,i+1);if(range.getBoundingClientRect().right>limit)break;characters=i+1;}
      const membership=row.querySelector(".issue-milestones"),reserved=membership?membership.getBoundingClientRect().width+4:0;
      return {id:row.dataset.key,characters,milestoneCharacters:Math.ceil(reserved/measure.measureText("0").width),height:row.getBoundingClientRect().height};
     });
     const labels=[...document.querySelectorAll('.issues .issue-label')].filter(n=>{const box=n.getBoundingClientRect(),parent=n.parentElement.getBoundingClientRect();return n.checkVisibility()&&parent.width>1&&box.left>=parent.left-1&&box.right<=parent.right+1&&box.bottom<=parent.bottom+1;}).length;
     return {rows,labels,overflow:document.documentElement.scrollWidth>innerWidth};
    })()`),context=JSON.stringify({font,key,floor,facts});
    check(JSON.stringify(facts.rows.map(r=>r.id).sort())===JSON.stringify([...floor.ids].sort()),'production title fixture must retain release rows '+context);
    const charactersByID=new Map(floor.ids.map((id,i)=>[id,floor.characters[i]]));
    check(facts.rows.every(row=>row.characters+row.milestoneCharacters>=charactersByID.get(row.id)),'issue titles and memberships must retain the release column space '+context);
    check(facts.labels>=floor.labels,'production labels must retain their release visibility '+context);
    check(!facts.overflow&&facts.rows.every(row=>row.height===37),'production title rows must stay one line '+context);
    results.push({font,key,...facts});
   }
  }
  await writeFile(client.artifacts+'/issue-title-release-floor.json',JSON.stringify({release:titleRelease.release,results},null,2)+'\n');
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 return results;
}
