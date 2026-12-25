import {writeFile} from 'node:fs/promises';
import {check,deadline} from './cdp.mjs';
import {logPaneLive} from './log-pane-live.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';

const ready = client => deadline('main command log',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(!screen.logBusy)resolve();else requestAnimationFrame(test);};test();})`));

export async function logPane(client) {
 const results=[],sourceChecks=[];
 for(const [state,id] of [['held','23420001'],['failed','23420002'],['passed','23420003'],['resumed','23420004']]) {
  await client.loaded('/runs/'+id,'.log-line');
  await classicScrollbar(client,17);
  await deadline('log snapshot',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(!screen.logBusy)resolve();else requestAnimationFrame(test);};test();})`));
  const labels=await client.evaluate(`[...document.querySelectorAll('.step-attempt option')].map(n=>n.textContent)`);
  check(labels.join(',')==='1 of 2,2 of 2','attempt labels exceed the total '+JSON.stringify(labels));
  const initial=await client.evaluate(`({text:screen.logRegions.output.textContent,sources:screen.logSources,size:document.querySelector('.step-size'),notice:document.querySelector('.log-status').textContent})`);
  check(!initial.text.includes('command attempt one'),'newest attempt mixed earlier output '+JSON.stringify({state,initial}));
  check(initial.text.includes('command attempt two')&&!initial.notice.includes('no output')&&initial.sources?.[0]?.container==='main'&&initial.size===null,'main command container was not displayed '+JSON.stringify({state,initial}));
  const combined=await client.evaluate(`get('/api/runs/${id}/logs?step=x-test&raw=true')`);
  check(combined.content.includes('command attempt one')&&combined.content.includes('command attempt two'),'fixture must expose aggregate unscoped logs');
  for(const width of [1440,1100,700,375,320])for(const palette of ['dark','light']) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   const metrics=await client.evaluate(`(async()=>{
    theme(${JSON.stringify(palette)});dispatchEvent(new Event('resize'));await document.fonts.ready;await new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)));
    const header=document.querySelector('.log-line'),name=header.querySelector('h2'),icon=header.querySelector('.step-icon'),status=header.querySelector('.step-status'),pod=header.querySelector('.step-pod');
    header.scrollIntoView({block:'center'});
    const rect=n=>n.getBoundingClientRect(),box=rect(header),nr=rect(name),ir=rect(icon),sr=rect(status),range=document.createRange();range.selectNodeContents(name);
    const actions=[...document.querySelectorAll('.loghead button')].filter(n=>n.closest('.log-tools, .step-more')||n.classList.contains('hold-release')).map(n=>{
     const r=rect(n),hit=document.elementFromPoint(r.left+r.width/2,r.top+r.height/2);
     return {text:n.textContent,moved:!!n.closest('.step-more'),visible:n.checkVisibility(),width:r.width,inside:r.left>=box.left-.5&&r.right<=box.right+.5,hit:n===hit||n.contains(hit),enabled:!n.disabled};
    });
    return {height:box.height,duration:header.querySelector('.duration')?.textContent,name:name.textContent,nameTitle:name.title,nameWidth:nr.width,needed:range.getBoundingClientRect().width,iconOverlap:ir.right>nr.left+.5||status.checkVisibility()&&nr.right>sr.left+.5,actions,pod:pod.title,podShown:pod.checkVisibility(),podWidth:rect(pod).width,podNeeds:pod.scrollWidth,overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth};
   })()`);
   if(width===1440||width===320) {
    const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
    await writeFile(`${client.artifacts}/log-pane-${state}-${palette}-${width}.png`,Buffer.from(shot.data,'base64'));
   }
   check(metrics.height===42&&metrics.duration==='12m 40s'&&!metrics.overflow&&metrics.name===(state==='passed'?'format':'test')&&metrics.nameTitle===metrics.name&&metrics.nameWidth>=metrics.needed-.5&&!metrics.iconOverlap&&metrics.actions.length===(state==='held'?4:3)&&metrics.actions.every(a=>a.visible&&a.width>0&&a.inside&&a.hit&&(a.text==='Rerun from here'?!a.enabled:a.enabled)),'log header hides name or actions '+JSON.stringify({state,width,palette,metrics}));
   check(!metrics.podShown||metrics.podWidth<1||metrics.nameWidth>=metrics.needed-.5,'pod squeezed step name '+JSON.stringify({state,width,palette,metrics}));
   check(metrics.pod.length>60&&(!metrics.podShown||metrics.podWidth<=metrics.podNeeds),'pod lost its full hover text '+JSON.stringify(metrics));
   const priorities=await client.evaluate(`(async()=>{
    const result=[],original=screen.logStep;
    for(const name of ['format','unit-tests','install-release-support-and-golangci-lint']) {
     replace(screen.logHeader,stepHeader({...original,name},screen));await Promise.resolve();
     const line=document.querySelector('.log-line');line.scrollIntoView({block:'center'});
     const heading=line.querySelector('h2'),pod=line.querySelector('.step-pod'),box=line.getBoundingClientRect(),hr=heading.getBoundingClientRect(),range=document.createRange();range.selectNodeContents(heading);
     const actions=[...document.querySelectorAll('.loghead button')].filter(n=>(n.closest('.log-tools, .step-more')||n.classList.contains('hold-release'))&&(n.checkVisibility()||n.matches('.log-tools button:first-child'))).map(n=>{const r=n.getBoundingClientRect(),hit=document.elementFromPoint(r.left+r.width/2,r.top+r.height/2);return n.checkVisibility()&&r.left>=box.left-.5&&r.right<=box.right+.5&&(hit===n||n.contains(hit));});
     result.push({name,title:heading.title,shown:hr.width,needs:range.getBoundingClientRect().width,pod:pod.getBoundingClientRect().width,height:box.height,actions:actions.length===(screen.logStep.status==='held'?4:3)&&actions.every(Boolean)});
    }
    replace(screen.logHeader,stepHeader(original,screen));return result;
   })()`);
   check(priorities.every(p=>p.height===42&&p.shown>=28&&p.title===p.name&&p.actions&&(p.pod<1||p.shown>=p.needs-.5)),'pod must disappear before shortening a step name '+JSON.stringify({state,width,palette,priorities}));
   check(width>=700||priorities.filter(p=>p.name==='format').every(p=>p.shown>=p.needs-.5),'phone short step name must fit '+JSON.stringify({state,width,palette,priorities}));
   results.push({state,width,palette,metrics,priorities});
  }
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:900,deviceScaleFactor:1,mobile:false});
  await client.evaluate(`theme('dark');document.querySelector('.step-attempt select').value='0';document.querySelector('.step-attempt select').dispatchEvent(new Event('change'));`);
  await ready(client);
  const attemptHeader=()=>client.evaluate(`({
   status:document.querySelector('.log-line .step-status').textContent.trim(),
   icon:document.querySelector('.log-line .step-icon').getAttribute('aria-label'),
   rail:document.querySelector('.steps [aria-current="step"] .step-icon')?.getAttribute('aria-label'),
   node:screen.logNode
  })`);
  const picked=await client.evaluate(`(async()=>{
   const before=screen.logRegions.output.textContent;await screen.logReload();await screen.read();await screen.logReload();
   Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async text=>{window.logPaneCopied=text;}}});
   [...document.querySelectorAll('.log-tools button')].find(n=>n.textContent==='Copy').click();
   [...document.querySelectorAll('.log-tools button')].find(n=>n.textContent==='Raw').click();
   const result={before,text:screen.logRegions.output.textContent,picked:screen.logAttempt,node:screen.logNode,raw:document.querySelector('dialog.raw-log').textContent,copied:window.logPaneCopied,size:document.querySelector('.step-size')};
   document.querySelector('dialog.raw-log').close();return result;
  })()`);
  check(picked.before.includes('command attempt one')&&picked.text===picked.before&&picked.picked===0&&picked.node==='command-one'&&picked.copied===picked.text&&picked.raw.includes(picked.text)&&picked.size===null,'picked attempt did not survive reload or Raw/Copy '+JSON.stringify({state,picked}));
  if(state==='passed'){
   const header=await attemptHeader();
   check(header.status==='failed'&&header.icon==='failed'&&header.rail==='passed','historical attempt borrowed the step result '+JSON.stringify(header));
  }
  await client.evaluate(`document.querySelector('.log-controls button').click()`);
  await ready(client);
  const earlier=await client.evaluate(`({text:screen.logRegions.output.textContent,node:screen.logNode,picked:screen.logAttempt})`);
  check(earlier.text.startsWith('earlier command attempt one')&&earlier.node==='command-one'&&earlier.picked===0,'earlier output lost selected command '+JSON.stringify(earlier));
  await client.evaluate('screen.logReload()');
  check(await client.evaluate('screen.logRegions.output.textContent')===earlier.text,'earlier output cursor did not survive reload');
  const reads=client.requests.filter(r=>r.path===`/api/runs/${id}/logs`&&new URL(r.url).searchParams.has('node_id')).map(r=>new URL(r.url).searchParams);
  sourceChecks.push({state,reads});
  if(state==='passed'){
   await client.evaluate(`const pick=document.querySelector('.step-attempt select');pick.value='1';pick.dispatchEvent(new Event('change'));`);
   await ready(client);
   await client.evaluate('screen.read()');
   await ready(client);
   const header=await attemptHeader();
   check(header.node==='command-two'&&header.status==='passed'&&header.icon==='passed'&&header.rail==='passed','newest attempt lost its result after refresh '+JSON.stringify(header));
  }
 }
 await logPaneLive(client.artifacts+'/live');
 for(const {state,reads} of sourceChecks) {
  check(reads.length>=4&&reads.every(q=>q.get('step')==='x-test'&&!q.has('container'))&&reads.slice(-4).every(q=>q.get('node_id')==='command-one')&&reads.at(-1).get('byte_offset')==='512','attempt reload read wrong source '+state);
 }
 return results;
}
