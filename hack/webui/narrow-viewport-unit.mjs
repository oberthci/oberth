import assert from 'node:assert/strict';
import {test} from 'node:test';
import vm from 'node:vm';
import {readFile} from 'node:fs/promises';
import {headerLabel} from './header-labels.mjs';
import {pageOverflow} from './page-overflow.mjs';
const source=(await readFile(new URL('./narrow-viewport.mjs',import.meta.url),'utf8')).replace(/^import .*;\n/gm,'').replace(/^export /gm,'');

// Model a status poll completing during every theme/frame wait, with no wall-clock race.
async function measurements() {
 let width=1280,gutter=15,page='',palette='auto';
 const version={textContent:'1'},measurements=[];
 const rect=()=>({left:0,right:width-gutter,width:width-gutter});
 const nav={querySelectorAll:()=>[]};
 const header={children:[],querySelector:selector=>selector==='nav'?nav:null,querySelectorAll:()=>[],getBoundingClientRect:rect};
 const root={get clientWidth(){return width-gutter;},get scrollWidth(){return width-gutter;}};
 const document={documentElement:root,body:{getBoundingClientRect:rect},querySelector:selector=>selector==='#server .ver'?version:header,querySelectorAll:()=>[]};
 const box={document,screen:{reading:null},getComputedStyle:()=>({}),get innerWidth(){return width;},requestAnimationFrame:fn=>fn()};
 vm.createContext(box);
 const runner={Buffer,headerLabel,pageOverflow,performance,console:{log:()=>{}},process:{argv:[],env:{}},writeFile:async()=>{},check:assert.ok,statusFacts:async()=>[{label:'Repositories',text:'1234, 12 upstreams'},{label:'Runs today',text:'5678, 1234 failed'}]};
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
   if(expression.startsWith('({theme:'))return {theme:'auto',saved:'auto',width:1280,nativeWidth:1280};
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
  assert.deepEqual(measured.map(row=>row.palette).sort(),['auto','color','dark','light','mono'],`shared header matrix at ${width}/${gutter}`);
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
  assert.deepEqual(measured.map(row=>row.palette).sort(),['auto','color','dark','light','mono'],`full header matrix at ${width}/${gutter}`);
 }
});
