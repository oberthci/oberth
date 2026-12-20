import assert from 'node:assert/strict';
import {test} from 'node:test';
import vm from 'node:vm';
import {headerLabel} from './header-labels.mjs';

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
test('the upstream control stays one line even across word boundaries',()=>{
 for(const collapsedSpace of [false,true]){
  const wrapped=label('Upstreams: all',11,{id:'upstream-toggle',collapsedSpace});
  assert.equal(wrapped.oneLine,false);assert.equal(wrapped.whole,false);
  assert.equal(label('Upstreams: all',99,{id:'upstream-toggle'}).whole,true);
 }
});
