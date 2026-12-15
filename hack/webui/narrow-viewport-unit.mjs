import assert from 'node:assert/strict';
import {test} from 'node:test';
import vm from 'node:vm';
import {readFile,writeFile,mkdtemp,rm} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {headerLabel} from './header-labels.mjs';
import {pageOverflow} from './page-overflow.mjs';
const source=(await readFile(new URL('./narrow-viewport.mjs',import.meta.url),'utf8')).replace(/^import .*;\n/gm,'').replace(/^export /gm,'');
const {headerRoomSweep,headerRoom}=vm.runInNewContext(source+';({headerRoomSweep,headerRoom})',{headerLabel,writeFile,check:assert.ok});

// Model a status poll completing during every theme/frame wait, with no wall-clock race.
async function measurements() {
 let width=1280,gutter=15,page='',palette='dark';
 const version={textContent:'1'},measurements=[];
 const rect=()=>({left:0,right:width-gutter,width:width-gutter});
 const nav={querySelectorAll:()=>[]};
 const header={children:[],querySelector:selector=>selector==='nav'?nav:null,querySelectorAll:()=>[],getBoundingClientRect:rect};
 const root={get clientWidth(){return width-gutter;},get scrollWidth(){return width-gutter;}};
 const document={documentElement:root,body:{getBoundingClientRect:rect},querySelector:selector=>selector==='#server .ver'?version:header,querySelectorAll:()=>[],createRange:()=>({selectNodeContents(){},getBoundingClientRect:rect})};
 header.querySelector=selector=>selector==='nav'?nav:header;
 const box={document,screen:{reading:null},getComputedStyle:()=>({display:'grid',paddingRight:'0px'}),get innerWidth(){return width;},requestAnimationFrame:fn=>fn()};
 vm.createContext(box);
 const runner={Buffer,headerLabel,pageOverflow,performance,console:{log:()=>assert.fail('viewport diagnostics must use scoped progress')},step:()=>{},process:{argv:[],env:{}},writeFile:async()=>{},check:assert.ok,statusFacts:async()=>[{label:'Repositories',text:'1234, 12 upstreams'},{label:'Runs today',text:'5678, 1234 failed'}]};
 vm.createContext(runner);
 vm.runInContext(source,runner);
 const client={
  artifacts:'/unused',loaded:async path=>{page=path;},
  cdp:async(method,args)=>{
   if(method==='Emulation.setDeviceMetricsOverride')width=args.width;
   if(method==='Page.getFrameTree')return {frameTree:{frame:{id:'frame'}}};
   if(method==='CSS.createStyleSheet')return {styleSheetId:'sheet'};
   if(method==='CSS.setStyleSheetText')gutter=Number(args.text.match(/width:(\d+)px/)[1]);
   if(method==='Page.captureScreenshot')return {data:''};
   return {};
  },
  evaluate:async expression=>{
   if(expression.startsWith('({theme:'))return {theme:'dark',saved:'dark',width:1280,nativeWidth:1280};
   if(expression.startsWith('theme(')){palette=JSON.parse(expression.slice(6,-1));return;}
   if(expression.includes("document.querySelector('header').hidden"))return;
   if(expression.includes('requestAnimationFrame')){version.textContent='1';return;}
   const value=vm.runInContext(expression,box);
   if(expression.includes('const root=document.documentElement'))measurements.push({width,gutter,page,palette,version:value.version});
   return value;
  },
 };
 // Screenshot writes are deliberately omitted; their contents do not affect these checks.
 await runner.narrowViewport(client,{baseline:true});
 return measurements;
}

test('header measurements cover 1000-1099 with both classic scrollbars',async()=>{
 const rows=await measurements();
 for(const width of [1000,1001,1039,1040,1066,1067,1099])for(const gutter of [15,17]){
  const measured=rows.filter(row=>row.page==='/repos?view=all'&&row.width===width&&row.gutter===gutter);
  assert.deepEqual(measured.map(row=>row.palette).sort(),['dark','light'],`shared header matrix at ${width}/${gutter}`);
 }
 for(const width of [1000,1099])for(const page of ['/issues?view=all','/status','/runs?view=all','/repos?view=all','/issues/12154','/runs/22222222'])assert.ok(rows.some(row=>row.width===width&&row.page===page),`${page}/${width}`);
});

test('each header measurement restores the release label after a status poll',async()=>{
 const rows=await measurements();
 assert.ok(rows.length);
 assert.ok(rows.every(row=>row.version==='v0.30.100-rc.12'),'a poll must not shorten the measured release label');
});

test('full header edge covers adjacent widths in every theme and gutter',async()=>{
 const rows=await measurements();
 for(const width of [1299,1300,1301])for(const gutter of [15,17]){
  const measured=rows.filter(row=>row.page==='/repos?view=all'&&row.width===width&&row.gutter===gutter);
  assert.deepEqual(measured.map(row=>row.palette).sort(),['dark','light'],`full header matrix at ${width}/${gutter}`);
 }
});


test('header room edges retain every palette and both classic gutters',async t=>{
 const directory=await mkdtemp(join(tmpdir(),'header-room-'));t.after(()=>rm(directory,{recursive:true}));
 const rows=await measurements();
 let width=0,gutter=0;
 const client={artifacts:directory,loaded:async()=>{},cdp:async(method,args)=>{
  if(method==='Emulation.setDeviceMetricsOverride')width=args.width;
  if(method==='Page.getFrameTree')return {frameTree:{frame:{id:'frame'}}};
  if(method==='CSS.createStyleSheet')return {styleSheetId:'sheet'};
  if(method==='CSS.setStyleSheetText')gutter=Number(args.text.match(/width:(\d+)px/)[1]);
 },evaluate:async text=>text.includes('.map(palette=>')?['dark','light'].map(palette=>({palette,padding:[5,5,5],room:32,client:width-gutter,scroll:width-gutter,labels:[]})):undefined};
 const samples=await headerRoomSweep(client);assert.equal(samples.length,8);
 assert.equal(JSON.parse(await readFile(directory+'/header-room-metrics.json','utf8')).length,8);
 rows.push(...samples.map(row=>({...row,page:'/repos?view=all'})));
 for(const width of [700,759,760,999,1000,1001,1100,1299,1300,1301])for(const gutter of [15,17]){
  const measured=rows.filter(row=>row.page==='/repos?view=all'&&row.width===width&&row.gutter===gutter);
  assert.deepEqual([...new Set(measured.map(row=>row.palette))].sort(),['dark','light'],`header room at ${width}/${gutter}`);
 }
});


test('header room measures fractional deficits, flex auto space and grid brand space',()=>{
 const previous={getBoundingClientRect:()=>({right:500})},server={previousElementSibling:previous,getBoundingClientRect:()=>({left:560.75})};
 const brand={getBoundingClientRect:()=>({width:140.25})},last={checkVisibility:()=>true,getBoundingClientRect:()=>({right:974.390625})};
 const header={style:{display:'flex',paddingRight:'12px',columnGap:'8px'},children:[last],querySelector:selector=>selector==='#server'?server:brand};
 const box={header,getComputedStyle:node=>node.style,document:{createRange:()=>({selectNodeContents(){},getBoundingClientRect:()=>({width:100})})}};vm.createContext(box);
 assert.equal(vm.runInContext('('+headerRoom.toString()+')(header,983)',box),49.359375);
 server.getBoundingClientRect=()=>({left:508});
 assert.equal(vm.runInContext('('+headerRoom.toString()+')(header,983)',box),-3.390625);
 header.style.display='grid';
 assert.equal(vm.runInContext('('+headerRoom.toString()+')(header,983)',box),36.859375);
});
