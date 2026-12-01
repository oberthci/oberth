import {writeFile} from 'node:fs/promises';
import {check,deadline,step} from './cdp.mjs';

// Exercise the rendered views and real query wire, including direct links. Each
// case can run alone for a removal control: --upstream-case=<name>.
export async function upstreams(client) {
 const results=[],only=process.argv.find(arg=>arg.startsWith('--upstream-case='))?.split('=')[1];
 const evaluate=client.evaluate;
 await client.loaded('/runs?upstreams=*','header:not([hidden]), #signin:not([hidden])');
 await evaluate(`localStorage.setItem('oberth.token',${JSON.stringify(client.token)});localStorage.removeItem('oberth.upstreams')`);
 const ready=async(path,selector)=>{await evaluate(`localStorage.removeItem('oberth.upstreams')`);await client.loaded(path,selector);};
 const settled=expression=>deadline('upstream view',()=>evaluate(`new Promise(resolve=>{const test=()=>{if(!(${expression}))return;observer.disconnect();resolve();};const observer=new MutationObserver(test);observer.observe(document.body,{subtree:true,childList:true,attributes:true});test();})`));
 const test=async(name,task)=>{if(only&&only!==name)return;step('upstream '+name);await task();results.push(name);};
 await test('discovery',async()=>{
  await ready('/runs','.runs a.row');
  const names=await evaluate(`Array.from(document.querySelectorAll('#upstream-options label')).map(label=>label.textContent)`);
  check(JSON.stringify(names)==='["empty","mirror","origin"]','upstream names did not come from server discovery, including the upstream without repositories '+JSON.stringify(names));
 });
 await test('global',async()=>{
  const selected=async expected=>{
   const state=await evaluate(`({pickers:document.querySelectorAll('#upstream-picker').length,query:new URLSearchParams(location.search).get('upstreams'),saved:localStorage.getItem('oberth.upstreams'),checked:Array.from(document.querySelectorAll('#upstream-options input:checked')).map(input=>input.dataset.key)})`);
   check(state.pickers===1&&state.query===expected&&state.saved===expected&&state.checked.join(',')===expected,'global upstream choice differs between URL, storage and header '+JSON.stringify(state));
  };
  const visit=async(path,selector)=>{
   await evaluate(`document.querySelector('nav a[href^="${path}"]').click()`);
   await settled(`!!document.querySelector(${JSON.stringify(selector)})`);
  };
  const issuesMatch=async upstream=>check(await evaluate(`(()=>{const places=Array.from(document.querySelectorAll('.issues a.row .place')).map(node=>node.title);return places.some(place=>place.startsWith('${upstream}/'))&&places.every(place=>place==='global'||place==='${upstream}'||place.startsWith('${upstream}/'));})()`),'issues did not use the global upstream choice');
  await ready('/runs?upstreams=*','.runs a.row');
  await evaluate(`document.querySelector('#upstream-toggle').click();Array.from(document.querySelectorAll('#upstream-options button')).find(button=>button.textContent==='None').click()`);
  await settled(`!!document.querySelector('.runs .empty')`);
  await evaluate(`document.querySelector('#upstream-options input[data-key="mirror"]').click()`);
  await settled(`!!document.querySelector('.runs a.row')`);
  await evaluate(`document.querySelector('#upstream-toggle').click()`);
  await selected('mirror');
  check(await evaluate(`document.querySelectorAll('.runs a.row').length===1&&document.querySelector('.runs .repo').title==='mirror/tools/cli'`),'run list did not use the global choice');
  await visit('/repos','.repos a.row');await selected('mirror');
  check(await evaluate(`document.querySelectorAll('.repos a.row').length===1&&document.querySelector('.repos a.row').dataset.key==='mirror/tools/cli'`),'repository page lost the global choice');
  await visit('/issues','.issues a.row');await selected('mirror');await issuesMatch('mirror');
  await visit('/status','.cards .card-value');await selected('mirror');
  check(await evaluate(`JSON.stringify(Array.from(document.querySelectorAll('.card-value')).slice(1).map(node=>node.textContent))==='["1","0","0","0","0"]'`),'status counts lost the global choice');
  await visit('/issues','.issues a.row');
  await evaluate(`document.querySelector('#upstream-toggle').click();document.querySelector('#upstream-options input[data-key="origin"]').click()`);
  await settled(`!!document.querySelector('.issues a.row')`);
  await selected('mirror,origin');
  await evaluate(`document.querySelector('#upstream-toggle').click()`);
  await visit('/runs','.runs a.row');await selected('mirror,origin');
  check(await evaluate(`document.querySelectorAll('.runs a.row').length===4`),'global union did not include both upstreams in Runs');
  await visit('/repos','.repos a.row');await selected('mirror,origin');
  check(await evaluate(`document.querySelectorAll('.repos a.row').length===3`),'global union did not include both upstreams in Repositories');
  await visit('/issues','.issues a.row');await selected('mirror,origin');
  await evaluate(`document.querySelector('#upstream-toggle').click()`);
  await evaluate(`document.querySelector('#upstream-options input[data-key="mirror"]').click()`);
  await settled(`!!document.querySelector('.issues a.row')`);
  await evaluate(`document.querySelector('#upstream-toggle').click()`);
  await selected('origin');await issuesMatch('origin');
  await visit('/runs','.runs a.row');await selected('origin');
  check(await evaluate(`document.querySelectorAll('.runs a.row').length===3&&Array.from(document.querySelectorAll('.runs .repo')).every(node=>node.title.startsWith('origin/'))`),'choice made on Issues did not filter Runs');
  await visit('/repos','.repos a.row');await selected('origin');
  check(await evaluate(`document.querySelectorAll('.repos a.row').length===2&&Array.from(document.querySelectorAll('.repos a.row')).every(node=>node.dataset.key.startsWith('origin/'))`),'choice made on Issues did not filter Repositories');
  await visit('/status','.cards .card-value');await selected('origin');
  check(await evaluate(`JSON.stringify(Array.from(document.querySelectorAll('.card-value')).slice(1).map(node=>node.textContent))==='["0","1","1","1","0"]'`),'choice made on Issues did not filter status counts');
  await client.loaded('/issues','.issues a.row');await selected('origin');await issuesMatch('origin');
  await client.loaded('/repos?upstreams=mirror','.repos a.row');await selected('mirror');
  await visit('/runs','.runs a.row');await selected('mirror');
  check(await evaluate(`document.querySelectorAll('.runs a.row').length===1`),'incoming shared URL did not replace the global choice');
 });
 await test('single_selector',async()=>{
  const audit=async()=>{
   const state=await evaluate(`(()=>{
    const picker=document.querySelector('#upstream-picker'),names=Array.from(picker.querySelectorAll('input')).map(node=>node.dataset.key);
    const label=node=>[node.id,node.name,node.getAttribute('aria-label'),node.title,...Array.from(node.labels||[]).map(label=>Array.from(label.childNodes).filter(child=>child.nodeType===3).map(child=>child.textContent).join('')),node.tagName==='BUTTON'?node.textContent:''].join(' ').trim();
    const duplicates=Array.from(document.querySelectorAll('input,select,button,[role=combobox],[role=checkbox]')).filter(node=>!picker.contains(node)&&!node.matches('.repo-group')).filter(node=>/(?:^|[^a-z])(?:upstreams?|forges?)(?:[^a-z]|$)/i.test(label(node))||(!node.closest('.log')&&((node.tagName==='SELECT'&&Array.from(node.options).some(option=>names.includes(option.value)))||(node.type==='checkbox'&&names.includes(node.value))))).map(label);
    return {pickers:document.querySelectorAll('#upstream-picker').length,duplicates,query:new URLSearchParams(location.search).get('upstreams'),saved:localStorage.getItem('oberth.upstreams')};
   })()`);
   check(state.pickers===1&&!state.duplicates.length,'duplicate upstream or forge chooser '+JSON.stringify(state));
   check(state.query==='origin'&&state.saved==='origin','another filter changed the global upstream choice '+JSON.stringify(state));
  };
  await ready('/runs?upstreams=origin&ref=refs%2Fheads%2Fmain','.runs a.row');await audit();
  const before=await evaluate(`document.querySelectorAll('.runs a.row').length`);
  await evaluate(`document.querySelector('.repo-side button.repo-group').click()`);
  check(await evaluate(`document.querySelectorAll('.runs a.row').length===${before}`),'repository disclosure filtered run data');await audit();
  await evaluate(`Array.from(document.querySelectorAll('.chips a')).find(node=>node.textContent==='failed').click()`);
  await settled(`new URLSearchParams(location.search).get('status')==='failed'&&!!document.querySelector('.runs a.row')`);
  await audit();
  check(await evaluate(`new URLSearchParams(location.search).get('ref')==='refs/heads/main'`),'status filter removed the branch filter');
  await evaluate(`const repoSelect=document.querySelector('.filters select');repoSelect.value='origin/team/api';repoSelect.dispatchEvent(new Event('change',{bubbles:true}))`);
  await settled(`new URLSearchParams(location.search).get('repo')==='origin/team/api'&&!!document.querySelector('.runs a.row')`);await audit();
  check(await evaluate(`new URLSearchParams(location.search).get('ref')==='refs/heads/main'&&new URLSearchParams(location.search).get('status')==='failed'`),'repository filter removed branch or status');
  await client.loaded('/repos?upstreams=origin','.repos a.row');await audit();
  await evaluate(`document.querySelector('main input[type=checkbox]').click()`);
  await settled(`new URLSearchParams(location.search).get('archived')==='include'&&!!document.querySelector('.repos a.row')`);await audit();
  await client.loaded('/issues?upstreams=origin','.issues a.row');await audit();
  await evaluate(`Array.from(document.querySelectorAll('.chips a')).find(node=>node.textContent.startsWith('active')).click()`);
  await settled(`new URLSearchParams(location.search).get('work_status')==='active'&&!!document.querySelector('.issues a.row')`);await audit();
  await evaluate(`document.querySelector('.chips a').click()`);
  await settled(`!new URLSearchParams(location.search).has('work_status')&&!!document.querySelector('.issues a.row')`);
  await evaluate(`const search=document.querySelector('.issue-search');search.value='cache';search.dispatchEvent(new Event('input',{bubbles:true}))`);
  await settled(`new URLSearchParams(location.search).get('query')==='cache'&&!!document.querySelector('.issues a.row')&&Array.from(document.querySelectorAll('.issues .title')).every(node=>node.textContent.toLowerCase().includes('cache'))`);await audit();
  await client.loaded('/status?upstreams=origin','.cards .card-value');await audit();
  await client.loaded('/runs/33333333?upstreams=origin','.terminal pre');await audit();
  check(await evaluate(`!!document.querySelector('.log select[aria-label="Attempt or container"]')`),'container selector was removed');
  await client.loaded('/issues/41?upstreams=origin','.issue h1');await audit();
 });
 await test('runs',async()=>{
  const mark=client.requests.length;
  await ready('/runs?upstreams=origin','.runs a.row');
  const rows=await evaluate(`({runs:Array.from(document.querySelectorAll('.runs a.row .repo')).map(node=>node.title),repos:Array.from(document.querySelectorAll('.repo-side a.repo-filter')).map(node=>node.title),options:Array.from(document.querySelectorAll('.filters option')).map(node=>node.value)})`);
  check(rows.runs.length===3&&rows.runs.every(repo=>repo.startsWith('origin/'))&&rows.repos.length===2&&rows.options.length===3,'hidden upstream remained in runs or repository filters '+JSON.stringify(rows));
  check(client.requests.slice(mark).some(request=>request.path==='/api/runs'&&new URL(request.url).searchParams.get('upstreams')==='origin'),'run list did not filter on the server');
  await ready('/runs?upstreams=mirror','.runs a.row');
  check(await evaluate(`document.querySelectorAll('.runs a.row').length===1&&document.querySelector('.runs a.row .repo').title==='mirror/tools/cli'`),'reverse upstream selection did not filter runs');
 });
 await test('paging',async()=>{
  const names=Array.from({length:33},(_,index)=>'source'+index);
  const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`const unfilteredFetch=window.fetch;window.fetch=async(path,options)=>{
   if(path.startsWith('/api/repos?'))return new Response(JSON.stringify({upstreams:${JSON.stringify(names)}.map(name=>({name})),repositories:[{repo:'source0/team/api'}]}));
   const response=await unfilteredFetch(path,options);
   if(!path.startsWith('/api/runs?'))return response;
   const page=await response.json(),older=new URL(path,location.href).searchParams.has('before');
   page.runs=[{...page.runs[0],repo:older?'source0/team/api':'hidden/team/api'}];page.next_cursor=older?null:'older';
   return new Response(JSON.stringify(page));
  };`});
  try {
   const mark=client.requests.length;
   await ready('/runs?upstreams='+names.join(','),'.runs .pager');
   check(await evaluate(`!!document.querySelector('.runs .empty')&&!document.querySelector('.runs a.row')`),'empty filtered page included hidden runs');
   check(client.requests.slice(mark).filter(request=>request.path==='/api/runs').every(request=>!new URL(request.url).searchParams.has('upstreams')),'large selection exceeded the API upstream limit');
   await evaluate(`document.querySelector('.runs .pager').click()`);await settled(`!!document.querySelector('.runs a.row')`);
   check(await evaluate(`document.querySelector('.runs .repo').title==='source0/team/api'&&new URLSearchParams(location.search).get('upstreams').split(',').length===33`),'empty-page cursor lost the selected upstreams');
  } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
 });
 await test('repos',async()=>{
  await ready('/repos?upstreams=mirror','.repos a.row');
  check(await evaluate(`document.querySelectorAll('.repos a.row').length===1&&document.querySelector('.repos a.row').dataset.key==='mirror/tools/cli'`),'repository page showed another upstream');
  await evaluate(`document.querySelector('main input').click()`);await settled(`document.querySelectorAll('.repos a.row').length===1`);
  check(await evaluate(`new URLSearchParams(location.search).get('upstreams')==='mirror'&&new URLSearchParams(location.search).get('archived')==='include'`),'archived toggle lost upstream choice');
 });
 await test('issues',async()=>{
  await ready('/issues?upstreams=origin','.issues a.row');
  const data=await evaluate(`({rows:Array.from(document.querySelectorAll('.issues a.row')).map(row=>({id:Number(row.dataset.key),place:row.querySelector('.place').title})),counts:Array.from(document.querySelectorAll('.chips .count')).map(node=>Number(node.textContent)),position:document.querySelector('.pages .position').textContent})`);
  // The fixture uses origin for id%5 0,1,3; global is 4. Every ninth id at
  // remainder 3 is closed. Independent arithmetic checks all list totals.
  const visible=id=>id%5!==2,open=id=>id%9!==3;
  const ids=Array.from({length:72},(_,i)=>i+1).filter(id=>visible(id)&&open(id)).reverse();
  check(JSON.stringify(data.rows.map(row=>row.id))===JSON.stringify(ids.slice(0,50))&&data.rows.every(row=>!row.place.startsWith('mirror')),'issue metadata escaped upstream selection '+JSON.stringify(data));
  check(data.counts[0]===ids.length&&data.counts[6]===Array.from({length:72},(_,i)=>i+1).filter(id=>visible(id)&&!open(id)).length&&data.position===`1-50 of ${ids.length}`,'issue counts or pager included hidden upstreams '+JSON.stringify(data));
  await evaluate(`document.querySelector('.pages a').click()`);await settled(`document.querySelector('.pages .position')?.textContent.startsWith('51-')`);
  check(await evaluate(`Array.from(document.querySelectorAll('.issues a.row')).every(row=>!row.querySelector('.place').title.startsWith('mirror'))&&new URLSearchParams(location.search).get('upstreams')==='origin'`),'issue paging lost upstream filter');
  await evaluate(`document.querySelector('.pages a').click()`);await settled(`document.querySelector('.pages .position')?.textContent.startsWith('1-50')`);
  await evaluate(`document.querySelector('.chips a:last-child').click()`);await settled(`document.querySelector('.chips a:last-child')?.getAttribute('aria-current')==='true'&&!!document.querySelector('.issues a.row')`);
  check(await evaluate(`Array.from(document.querySelectorAll('.issues a.row')).every(row=>row.querySelector('.state').textContent==='closed')&&new URLSearchParams(location.search).get('upstreams')==='origin'`),'closed issue chip lost upstream filter');
 });
 await test('details',async()=>{
  const mark=client.requests.length;
  await ready('/runs/33333333?upstreams=mirror','.run-head .empty');
  check(await evaluate(`!document.querySelector('.steps a.row,.terminal,.run-head .run-summary,main .toolbar button')`),'hidden run kept steps, logs or hold controls');
  check(!client.requests.slice(mark).some(request=>{const value=request.body&&JSON.parse(request.body);return value?.params?.name==='run_hold_list';}),'hidden run read hold details');
  await ready('/issues/47?upstreams=origin','.issue .empty');
  check(await evaluate(`!document.querySelector('.issue h1,.issue-body')`),'direct hidden issue displayed its body');
  await ready('/runs/33333333?upstreams=origin','.steps a.row');
  await ready('/issues/41?upstreams=origin','.issue h1');
 });
 await test('counts',async()=>{
  await ready('/status?upstreams=mirror','.cards .card-value');
  const values=await evaluate(`Array.from(document.querySelectorAll('.card-value')).map(node=>node.textContent)`);
  check(JSON.stringify(values)==='["ready","1","0","0","0","0"]','status counts included hidden upstreams '+JSON.stringify(values));
 });
 await test('persistence',async()=>{
  await ready('/runs','.runs a.row');
  await evaluate(`document.querySelector('#upstream-toggle').click();document.querySelector('#upstream-options input[data-key="mirror"]').click()`);
  await settled(`document.querySelectorAll('.runs a.row').length===3`);
  check(await evaluate(`localStorage.getItem('oberth.upstreams')==='empty,origin'`),'checkbox choice was not persisted');
  await client.loaded('/repos','.repos a.row');
  check(await evaluate(`new URLSearchParams(location.search).get('upstreams')==='empty,origin'&&document.querySelectorAll('.repos a.row').length===2`),'saved choice did not survive reload');
 });
 await test('url',async()=>{
  await evaluate(`localStorage.setItem('oberth.upstreams','mirror')`);
  await client.loaded('/runs?upstreams=origin','.runs a.row');
  check(await evaluate(`document.querySelectorAll('.runs a.row').length===3`),'URL did not override browser storage');
  const target=await evaluate(`document.querySelector('nav a[href^="/repos"]').getAttribute('href')`);
  check(target==='/repos?upstreams=origin','navigation link lost URL scope '+target);
  await evaluate(`document.querySelector('nav a[href^="/repos"]').click()`);await settled(`document.querySelectorAll('.repos a.row').length===2`);
  await evaluate(`chooseUpstreams(['mirror'])`);await settled(`document.querySelectorAll('.repos a.row').length===1`);
  await evaluate(`history.back()`);await settled(`document.querySelectorAll('.repos a.row').length===2`);
  check(await evaluate(`new URLSearchParams(location.search).get('upstreams')==='origin'`),'back did not restore URL selection');
  await ready('/runs?upstreams=*','.runs a.row');
  check(await evaluate(`document.querySelectorAll('.runs a.row').length===4&&Array.from(document.querySelectorAll('#upstream-options input')).every(input=>input.checked)`),'explicit all did not round-trip');
  await ready('/runs','.runs a.row');
  await evaluate(`chooseUpstreams(['mirror'])`);await settled(`document.querySelectorAll('.runs a.row').length===1`);
  await evaluate(`history.back()`);await settled(`document.querySelectorAll('.runs a.row').length===4`);
  check(await evaluate(`new URLSearchParams(location.search).get('upstreams')==='*'&&localStorage.getItem('oberth.upstreams')==='*'`),'Back to the default view retained a saved subset');
  await client.loaded('/repos','.repos a.row');
  check(await evaluate(`document.querySelectorAll('.repos a.row').length===3`),'reloading the default view restored a subset');
 });
 await test('none',async()=>{
  await ready('/runs?upstreams=','.runs .empty');
  check(await evaluate(`!document.querySelector('.runs a.row,.repo-filter')&&document.querySelector('.filters select').options.length===1`),'empty selection showed runs');
  await evaluate(`document.querySelector('#upstream-toggle').click();Array.from(document.querySelectorAll('#upstream-options button')).find(button=>button.textContent==='All').click()`);await settled(`document.querySelectorAll('.runs a.row').length===4`);
  await evaluate(`Array.from(document.querySelectorAll('#upstream-options button')).find(button=>button.textContent==='None').click()`);await settled(`!!document.querySelector('.runs .empty')`);
  await client.loaded('/repos','.repos .empty');
  check(await evaluate(`new URLSearchParams(location.search).has('upstreams')&&new URLSearchParams(location.search).get('upstreams')===''`),'empty selection did not persist across reload');
  await ready('/repos?upstreams=','.repos .empty');
  check(await evaluate(`!document.querySelector('.repos a.row')`),'empty selection showed repositories');
  await ready('/issues?upstreams=','.issues a.row');
  check(await evaluate(`Array.from(document.querySelectorAll('.issues .place')).every(node=>node.title==='global')`),'empty selection showed upstream issues');
  await ready('/status?upstreams=','.cards .card-value');
  check(await evaluate(`Array.from(document.querySelectorAll('.card-value')).slice(1).every(node=>node.textContent==='0')`),'empty selection showed run totals');
 });
 await test('storage',async()=>{
  await ready('/runs','.runs a.row');
  const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`Storage.prototype.getItem=()=>{throw new Error('storage disabled')};Storage.prototype.setItem=()=>{throw new Error('storage disabled')};const authenticatedFetch=window.fetch;window.fetch=(path,options={})=>authenticatedFetch(path,{...options,headers:{...options.headers,Authorization:'Bearer '+${JSON.stringify(client.token)}}});`});
  try {
   await client.loaded('/runs?upstreams=mirror','.runs a.row');
   check(await evaluate(`document.querySelectorAll('.runs a.row').length===1&&document.querySelector('#upstream-toggle').textContent==='Upstreams: 1'`),'selection failed without local storage');
   await evaluate(`chooseUpstreams([])`);await settled(`!!document.querySelector('.runs .empty')`);
  } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}

 });
 await test('keyboard',async()=>{
  await ready('/runs','.runs a.row');
  await client.cdp('Page.bringToFront');
  await evaluate(`document.querySelector('#upstream-toggle').focus()`);
  await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Enter',code:'Enter',text:'\r',unmodifiedText:'\r',windowsVirtualKeyCode:13});
  await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});
  check(await evaluate(`document.querySelector('#upstream-toggle').getAttribute('aria-expanded')==='true'&&!document.querySelector('#upstream-options').hidden`),'keyboard did not open disclosure');
  await evaluate(`document.querySelector('#upstream-options input[data-key="mirror"]').focus()`);
  await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:' ',code:'Space',text:' ',unmodifiedText:' ',windowsVirtualKeyCode:32});
  await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key:' ',code:'Space',windowsVirtualKeyCode:32});
  await settled(`document.querySelectorAll('.runs a.row').length===3`);
  check(await evaluate(`document.activeElement.dataset.key==='mirror'&&!document.activeElement.checked`),'checkbox focus lost on redraw');
  await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  check(await evaluate(`document.activeElement.id==='upstream-toggle'&&document.querySelector('#upstream-options').hidden&&document.querySelector('#upstream-toggle').getAttribute('aria-expanded')==='false'`),'Escape did not close and restore focus');
  await client.cdp('Accessibility.enable');
  await evaluate(`document.querySelector('#upstream-toggle').click()`);
  const tree=await client.cdp('Accessibility.getFullAXTree');
  check(tree.nodes.some(node=>node.role?.value==='button'&&node.name?.value==='Select upstreams')&&['empty','mirror','origin'].every(name=>tree.nodes.some(node=>node.role?.value==='checkbox'&&node.name?.value===name)),'selector missing accessible button or checkbox labels');
  for(const width of [320,360,760,1024,1280]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   check(await evaluate(`document.documentElement.scrollWidth<=${width}&&document.querySelector('#upstream-options').getBoundingClientRect().right<=${width}&&document.querySelector('#upstream-options').getBoundingClientRect().left>=0`),'upstream menu overflowed at '+width);
   check(await evaluate(`getComputedStyle(document.querySelector('#upstream-options')).position===${JSON.stringify(width<760?'fixed':'absolute')}&&Array.from(document.querySelectorAll('#upstream-options label')).every(label=>label.getBoundingClientRect().height===document.querySelector('#upstream-options label').getBoundingClientRect().height)`),'dropdown lost its position or uniform rows at '+width);
   if(width===360||width===1280){const capture=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(`${client.artifacts}/upstreams-${width}.png`,Buffer.from(capture.data,'base64'));}
  }
  await client.cdp('Emulation.clearDeviceMetricsOverride');
 });
 await evaluate(`localStorage.removeItem('oberth.upstreams')`);
 return results;
}
