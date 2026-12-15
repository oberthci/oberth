import {writeFile} from 'node:fs/promises';
import {check,deadline} from './cdp.mjs';

// Exercise the real renderers against invented facts on the local example server.
export async function webFacts(client,{assertions=true,phase='after'}={}) {
 const results=[],failures=[];
 const expect=(ok,message,facts)=>{if(!ok)failures.push({message,...facts});};
 const capture=async name=>{
  const size=await client.evaluate('({width:innerWidth,height:document.documentElement.scrollHeight})');
  const shot=await client.cdp('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip:{x:0,y:0,...size,scale:1}});
  await writeFile(`${client.artifacts}/${phase}-${name}.png`,Buffer.from(shot.data,'base64'));
 };
 const ready=()=>deadline('web facts log',()=>client.evaluate(`new Promise(resolve=>{const test=()=>{if(!screen.logBusy)resolve();else requestAnimationFrame(test);};test();})`));
 for(const width of [390,1400])for(const theme of ['dark','light']) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  await client.loaded('/repos?view=all&upstreams=*','.repos a.row');
  await client.evaluate(`theme(${JSON.stringify(theme)})`);
  // Long names and a maximum-length reason must share the same one-line row.
  const reason=await client.evaluate(`(()=>{
   const list=document.querySelector('.repos');
   list.replaceChildren(h('div',{class:'row head'},...['Repository','Default branch','Latest on main','When','last runs','Reason'].map(word=>h('span',{},word))),
    ...['default branch failed','R'.repeat(40),''].map((why,i)=>repoRow({repo:'origin/team/repository-with-a-long-name-'+i,default_branch:'main',branch_count:2,ssh_identity:{source:'upstream'}},why,'repository-with-a-long-name-'+i)));
   fitTabs(main);
   return {page:document.documentElement.scrollWidth,client:document.documentElement.clientWidth,list:list.scrollWidth,room:list.clientWidth,
    rows:[...list.querySelectorAll('a.row')].map(row=>{const why=row.querySelector('.repo-why'),s=getComputedStyle(why);return {height:row.getBoundingClientRect().height,text:why.textContent,title:why.title,visible:why.checkVisibility(),width:why.clientWidth,scroll:why.scrollWidth,ellipsis:s.textOverflow,nowrap:s.whiteSpace}})};
  })()`);
  expect(reason.page<=reason.client&&reason.list<=reason.room,'repositories must not scroll sideways',{width,theme,reason});
  expect(reason.rows.every(row=>row.height===37),'repository rows must remain one line',{width,theme,reason});
  expect(reason.rows.filter(row=>row.text).every(row=>row.visible&&row.width>0&&row.title===row.text&&(width>=500||row.ellipsis==='ellipsis'&&row.nowrap==='nowrap')),'phone reason must remain visible',{width,theme,reason});
  if(width<500)expect(reason.rows.some(row=>row.scroll>row.width),'phone reason must exercise ellipsis',{width,theme,reason});
  results.push({width,theme,reason});await capture(`repositories-${width}-${theme}`);

  await client.loaded('/runs?view=all&upstreams=*','.run-side .ms-row:not(.priority-row)');
  // Reuse the production row nodes; vary only the catalog's size.
  const borders=[];
  for(const count of [1,3,20]){
   const border=await client.evaluate(`(()=>{
   const side=document.querySelector('.run-side'),original=[...side.querySelectorAll('.ms-row:not(.priority-row)')].map(row=>row.cloneNode(true));
   const count=${count};
    side.querySelectorAll('.ms-row:not(.priority-row)').forEach(row=>row.remove());
    side.append(...Array.from({length:count},(_,i)=>{const row=original[i%original.length].cloneNode(true);row.dataset.key='invented-'+i;return row}));
    const divider=side.previousElementSibling,box=side.getBoundingClientRect(),parent=side.parentElement.getBoundingClientRect(),last=side.lastElementChild,s=getComputedStyle(last),ds=getComputedStyle(divider),db=divider.getBoundingClientRect(),ss=getComputedStyle(side);
    return {count,top:box.top,dividerTop:db.top,frame:ss.borderBottomWidth,frameColor:ss.borderBottomColor,radius:ss.borderBottomLeftRadius,height:box.height,parentHeight:parent.height,bottom:box.bottom,parentBottom:parent.bottom,dividerBottom:db.bottom,dividerRight:db.right,left:box.left,dividerEdge:ds.borderRightWidth,dividerColor:ds.borderRightColor,lastBottom:last.getBoundingClientRect().bottom,line:s.borderBottomColor,shadow:s.boxShadow,expected:(()=>{const probe=original[0].cloneNode(true);side.insertBefore(probe,last);const line=getComputedStyle(probe).borderBottomColor;probe.remove();return line})(),border:s.borderBottomWidth,rows:[...side.querySelectorAll('.ms-row:not(.priority-row)')].map(row=>row.getBoundingClientRect().height),visible:side.checkVisibility()};
  })()`);
   borders.push(border);await capture(`runs-${count}-${width}-${theme}`);
  }
  for(const border of borders)if(border.visible){
   expect(border.frame==='1px'&&border.frameColor===border.expected&&border.radius==='8px'&&Math.abs(border.bottom-border.lastBottom-1)<1,'sidebar floating frame must close its last row',{width,theme,border});
   expect(border.line==='rgba(0, 0, 0, 0)'&&border.shadow==='none','sidebar and frame must not double the bottom line',{width,theme,border});
   expect((width>=1100?Math.abs(border.left-border.dividerRight-16)<1&&Math.abs(border.top-border.dividerTop)<1:Math.abs(border.top-border.dividerBottom-16)<1)&&border.rows.every(height=>height===37),'sidebar floats beside or below the list with equal rows',{width,theme,border});
  }
  results.push({width,theme,borders});

  await client.loaded('/runs/23420003?upstreams=*','.log-line');await ready();
  const detail=await client.evaluate(`(async()=>{
   const selected=screen.selected,run=screen.run,original=fetch;
   window.fetch=(path,options)=>new URL(path,location.href).pathname.endsWith('/logs')?Promise.resolve(new Response(JSON.stringify({content:window.webFactsContent||'',meta:{},usage:{body:{logical:987654}}}))):original(path,options);
   const buttons=[];
   try {
    for(const next of ['Ask an operator to promote.','oberth log '+run.id,'oberth promote '+run.commit_sha]){
     const offered={...run,status:'passed',assist_count:0,assistance_exclusion:null,ref:'refs/heads/topic',next};
     const actions=runActions(screen,offered,[{repo:run.repo,default_branch:'main'}]);
     document.querySelector('.run-actions').replaceWith(actions);
     buttons.push({next,labels:[...actions.children].map(node=>node.textContent)});
    }
    const logs=[];
    for(const status of ['passed','failed','cancelled','running','held'])for(const content of ['', 'command output\\n']){
     screen.logStep={...screen.logStep,status};window.webFactsContent=content;await screen.logReload();
     const terminal=document.querySelector('.terminal');logs.push({status,content,shown:terminal.checkVisibility(),height:terminal.getBoundingClientRect().height,text:screen.logRegions.output.textContent});
    }
    screen.logStep={...screen.logStep,status:'passed'};window.webFactsContent='';await screen.logReload();
    return {selected,after:screen.selected,name:document.querySelector('.log-line h2').textContent,size:document.querySelector('.step-size')?.textContent,buttons,logs};
   } finally {window.fetch=original;}
  })()`);
  expect(detail.selected===detail.after&&detail.name==='format'&&!detail.size,'step selection stays and whole-run size leaves its header',{width,theme,detail});
  expect(detail.buttons.every(item=>item.labels.includes('Promote')===item.next.startsWith('oberth promote ')),'promotion must follow the caller offer',{width,theme,buttons:detail.buttons});
  expect(detail.logs.every(log=>log.shown===(!!log.content||['running','held'].includes(log.status))),'empty finished logs hide; live and nonempty logs keep their terminal',{width,theme,logs:detail.logs});
  results.push({width,theme,detail});await capture(`finished-empty-log-${width}-${theme}`);
 }
 // The last-row selector is shared by every row list; record all actual page users.
 for(const width of [390,1400])for(const path of ['/runs','/repos','/issues','/issues/42','/issues/42?tab=activity','/issues?agents=online','/status','/runs/22222222']){
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  await client.loaded(path,'main .row');await client.evaluate('screen.reading');
  for(const theme of ['dark','light']){
   const lists=await client.evaluate(`(()=>{
    theme(${JSON.stringify(theme)});
    const painted=(style,edge)=>parseFloat(style['border'+edge+'Width'])>0&&style['border'+edge+'Color']!=='rgba(0, 0, 0, 0)';
    const rows=[...document.querySelectorAll('.row:last-child')].filter(row=>row.checkVisibility()).map(row=>{
     const s=getComputedStyle(row),b=row.getBoundingClientRect();let duplicate=false;
     for(let p=row.parentElement;p&&p!==document.body;p=p.parentElement){
      const ps=getComputedStyle(p),pb=p.getBoundingClientRect();
      if(painted(ps,'Bottom')&&Math.abs(pb.bottom-b.bottom-parseFloat(ps.borderBottomWidth))<.1)duplicate=true;
      const next=p.nextElementSibling?.matches('.pages')?p.nextElementSibling:p.nextElementSibling?.querySelector('.pages');
      if(next&&painted(getComputedStyle(next),'Top')&&Math.abs(next.getBoundingClientRect().top-b.bottom)<.1)duplicate=true;
     }
     return {parent:row.parentElement.className,duplicate:painted(s,'Bottom')&&duplicate};
    });
    return {rows,corners:[...document.querySelectorAll('.list-panel')].map(panel=>getComputedStyle(panel).borderBottomLeftRadius)};
   })()`);
   expect(lists.rows.every(row=>!row.duplicate),'shared lists must not double their final boundary',{path,width,theme,lists});
   expect(lists.corners.every(radius=>radius==='8px'),'list panels keep rounded corners',{path,width,theme,lists});
   results.push({path,width,theme,lists});
  }
 }
 await writeFile(`${client.artifacts}/${phase}-webfacts.json`,JSON.stringify({results,failures},null,2)+'\n');
 if(assertions)check(!failures.length,'web facts '+JSON.stringify(failures));
 return {results,failures};
}
