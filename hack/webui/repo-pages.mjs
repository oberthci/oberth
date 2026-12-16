import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';

// Invented catalog, including zero-run repositories: exercise production pagination.
export async function repoPages(client) {
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const repoPagesFetch=fetch;
  window.repoPagesState={count:25,reads:[]};
  window.fetch=(path,options)=>{
   const url=new URL(path,location.href),s=repoPagesState;
   if(['/api/repos','/api/runs','/api/runs/counts'].includes(url.pathname))s.reads.push(String(path));
   if(url.pathname==='/api/repos'){
    const repositories=Array.from({length:s.count},(_,i)=>({repo:'origin/team/widget-'+String(i+1).padStart(2,'0')}));
    const repo=url.searchParams.get('repo');
    return Promise.resolve(new Response(JSON.stringify({repositories:repo?repositories.filter(r=>r.repo===repo||r.repo.endsWith('/'+repo)):repositories})));
   }
   return repoPagesFetch(path,options);
  };`});
 const results=[];
 const facts=()=>client.evaluate(`(()=>{
  const side=main.querySelector('.run-side'),pages=side.querySelector('.pages');
  return {position:pages?.querySelector('.position').textContent,rows:[...side.querySelectorAll('[data-repo]')].map(row=>({repo:row.dataset.repo,count:row.querySelector('.ms-count').textContent,selected:row.getAttribute('aria-pressed'),height:row.getBoundingClientRect().height,nowrap:getComputedStyle(row.querySelector('.ms-name')).whiteSpace})),
   noScroll:[side,...side.querySelectorAll('*')].every(node=>node.scrollHeight===node.clientHeight),overflow:document.documentElement.scrollWidth>innerWidth,url:location.href,reads:repoPagesState.reads.length};
 })()`);
 const page=async index=>{await client.evaluate(`main.querySelector('.run-side .pages').children[${index}].click()`);return facts();};
 try {
  for(const width of [1440,1200,390]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:700,deviceScaleFactor:1,mobile:false});
   await client.loaded('/runs?view=all&upstreams=*','.run-side [data-repo]');await client.evaluate('screen.reading');
   const first=await facts();
   check(first.rows.length===10&&first.position==='1-10 of 25','repository first page must show ten of 25 '+JSON.stringify(first));
   check(first.rows.every((r,i)=>r.repo==='origin/team/widget-'+String(i+1).padStart(2,'0')&&r.count==='0'),'repository order and zero counts must remain intact '+JSON.stringify(first));
   const second=await page(2);
   check(second.rows.length===10&&second.position==='11-20 of 25'&&second.rows[0].repo==='origin/team/widget-11','repository next page must show 11-20 '+JSON.stringify(second));
   check(second.reads===first.reads&&second.url===first.url,'repository paging must be local '+JSON.stringify({first,second}));
   await client.evaluate(`main.querySelector('.run-side [data-repo="origin/team/widget-14"]').click()`);await client.evaluate('screen.reading');
   await client.evaluate('refresh(screen)');const selected=await facts();
   check(selected.position==='11-20 of 25'&&selected.rows.find(r=>r.selected==='true')?.repo==='origin/team/widget-14','selected repository must keep its page after the run list reloads '+JSON.stringify(selected));
   for(const selector of ['origin/team/widget-14','widget-14']) {
    await client.loaded('/runs?view=all&upstreams=*&repos='+selector,'.run-side [aria-pressed="true"]');await client.evaluate('screen.reading');
    const linked=await facts();check(linked.position==='11-20 of 25'&&linked.rows.find(r=>r.selected==='true')?.repo==='origin/team/widget-14','selected repository URL must open its page '+JSON.stringify(linked));
   }
   const third=await page(2);check(third.rows.length===5&&third.position==='21-25 of 25','repository last page must show remainder '+JSON.stringify(third));
   for(const state of [first,second,selected,third])check(state.noScroll&&!state.overflow&&state.rows.every(r=>r.height===37&&r.nowrap==='nowrap'),'repository panel must not scroll or wrap '+JSON.stringify({width,state}));
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/repo-pages-'+width+'.png',Buffer.from(shot.data,'base64'));
   for(const count of [10,1,0]) {
    await client.evaluate(`repoPagesState.count=${count};screen.discovery=null;history.replaceState(null,'','/runs?view=all&upstreams=*');refresh(screen)`);await client.evaluate('screen.reading');
    const small=await facts();check(small.rows.length===count&&!small.position&&small.noScroll&&!small.overflow,'small catalog must show all rows without a pager '+JSON.stringify({count,small}));
   }
   results.push({width,first,second,selected,third});
  }
  await writeFile(client.artifacts+'/repo-pages.json',JSON.stringify(results,null,2)+'\n');
 } finally {
  await client.evaluate('screen.controller.abort()');
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
 }
}
