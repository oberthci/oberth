import assert from 'node:assert/strict';
import {test} from 'node:test';
import vm from 'node:vm';
import {headerLabel} from './header-labels.mjs';
import {narrowWidths,viewportCases} from './narrow-viewport.mjs';

function label(text,split,{collapsedSpace=false,clipped=false,id}={}) {
 const glyphs=[...text].map((char,index)=>collapsedSpace&&char===' '?null:{left:(index<split?index:index-split)*6,right:(index<split?index:index-split)*6+6,top:index<split?10:30,bottom:index<split?22:42,width:6,height:12});
 const textNode={data:text,parentElement:{checkVisibility:()=>true}};
 const node={id,textContent:text,clientWidth:100,scrollWidth:clipped?101:100,getBoundingClientRect:()=>({left:0,right:100})};
 const header={getBoundingClientRect:()=>({top:0,bottom:80})};
 const document={
  createTreeWalker:()=>{let done=false;return {nextNode:()=>{if(done)return null;done=true;return textNode;}};},
  createRange:()=>{let index;return {setStart:(_,offset)=>{index=offset;},setEnd:()=>{},getClientRects:()=>glyphs[index]?[glyphs[index]]:[]};},
 };
 return vm.runInNewContext('('+headerLabel.toString()+')(node,header,100)',{document,NodeFilter:{SHOW_TEXT:4},node,header});
}
test('input placeholders use the border box without subtracting native search padding twice',()=>{
 const style={fontStyle:'normal',fontWeight:'400',fontSize:'11px',fontFamily:'monospace',letterSpacing:'normal',paddingLeft:'10px',paddingRight:'10px',borderLeftWidth:'1px',borderRightWidth:'1px'};
 const document={createElement:()=>({getContext:()=>({measureText:()=>({width:112})})})};
 for(const [width,whole] of [[134,true],[133,false],[110,false]])for(const clientWidth of [width-2,width-22]) {
  const node={tagName:'INPUT',placeholder:'Filter milestones',clientWidth,getBoundingClientRect:()=>({left:0,right:width,top:0,bottom:28,width})};
  const header={getBoundingClientRect:()=>({top:0,bottom:44})};
  const measured=vm.runInNewContext('('+headerLabel.toString()+')(node,header,200)',{document,node,header,getComputedStyle:()=>style});
  assert.equal(measured.available,width-22);assert.equal(measured.whole,whole);
 }
});

test('header labels reject mid-word breaks even when every glyph fits',()=>{
 for(const [text,split] of [['Repositories',7],['oberth',5],['Upstreams: all',5]]) {
  const measured=label(text,split);
  assert.equal(measured.whole,true);
  assert.equal(measured.breaks.length,1,text);
 }
});
test('header labels allow space wraps including collapsed spaces',()=>{
 for(const collapsedSpace of [false,true]) {
  const measured=label('Theme: light',7,{collapsedSpace});
  assert.equal(measured.whole,true);
  assert.equal(measured.breaks.length,0);
 }
});
test('header labels still reject clipped text',()=>{
 assert.equal(label('Repositories',99,{clipped:true}).whole,false);
});
test('narrow viewport samples coarse interiors and every breakpoint edge',()=>{
 assert.ok(narrowWidths.filter(width=>width<1000).length<=25,'narrow sampling must stay bounded');
 for(let width=320;width<1000;width+=40)assert.ok(narrowWidths.includes(width),String(width));
 for(const width of [320,359,360,399,400,599,600,759,760,999,1000])assert.ok(narrowWidths.includes(width),String(width));
});

test('viewport plan bounds repeated matrices and preserves route and fact coverage',()=>{
 assert.ok(viewportCases.length<=325,'matrix cost must stay bounded');
 assert.equal(new Set(viewportCases.map(c=>[c.page,c.width,c.gutter,c.palette].join('/'))).size,viewportCases.length);
 for(const width of [320,359,360,399,400,599,600,759,760,999,1220,1299,1300,1301])assert.equal(viewportCases.filter(c=>c.page==='repos'&&c.width===width).length,4,String(width));
 for(const page of ['issues','status','runs','repos','issue-detail','run-detail'])for(const width of [320,999,1220,1440])assert.ok(viewportCases.some(c=>c.page===page&&c.width===width),`${page}/${width}`);
 for(const width of [320,599,600,1440])for(const palette of ['dark','light'])assert.ok(viewportCases.some(c=>c.page==='status'&&c.width===width&&c.palette===palette&&c.gutter===17),`${width}/${palette}`);
 const issuePhone=viewportCases.filter(c=>c.page==='issues'&&c.width===320);
 assert.deepEqual(issuePhone.map(c=>[c.palette,c.gutter]).sort(),['dark','light'].map(palette=>[palette,17]).sort(),'original #2321 Issues repro stays covered in every theme');
 for(const row of viewportCases)if(!['repos','status'].includes(row.page)&&!(row.page==='issues'&&row.width===320))assert.equal(viewportCases.filter(c=>c.page===row.page&&c.width===row.width).length,1);
});

test('issue detail checks the narrow panel and its breakpoint in the affected theme',()=>{
 for(const width of [320,340,360])assert.ok(viewportCases.some(row=>row.page==='issue-detail'&&row.width===width&&row.palette==='light'&&row.gutter===17),String(width));
});

test('the upstream control stays one line even across word boundaries',()=>{
 for(const collapsedSpace of [false,true]){
  const wrapped=label('Upstreams: all',11,{id:'upstream-toggle',collapsedSpace});
  assert.equal(wrapped.oneLine,false);assert.equal(wrapped.whole,false);
  assert.equal(label('Upstreams: all',99,{id:'upstream-toggle'}).whole,true);
 }
});
