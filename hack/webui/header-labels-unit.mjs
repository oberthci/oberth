import assert from 'node:assert/strict';
import {test} from 'node:test';
import vm from 'node:vm';
import {headerLabel} from './header-labels.mjs';
import {narrowWidths} from './narrow-viewport.mjs';

function label(text,split,{collapsedSpace=false,clipped=false}={}) {
 const glyphs=[...text].map((char,index)=>collapsedSpace&&char===' '?null:{left:(index<split?index:index-split)*6,right:(index<split?index:index-split)*6+6,top:index<split?10:30,bottom:index<split?22:42,width:6,height:12});
 const textNode={data:text,parentElement:{checkVisibility:()=>true}};
 const node={textContent:text,clientWidth:100,scrollWidth:clipped?101:100,getBoundingClientRect:()=>({left:0,right:100})};
 const header={getBoundingClientRect:()=>({top:0,bottom:80})};
 const document={
  createTreeWalker:()=>{let done=false;return {nextNode:()=>{if(done)return null;done=true;return textNode;}};},
  createRange:()=>{let index;return {setStart:(_,offset)=>{index=offset;},setEnd:()=>{},getClientRects:()=>glyphs[index]?[glyphs[index]]:[]};},
 };
 return vm.runInNewContext('('+headerLabel.toString()+')(node,header,100)',{document,NodeFilter:{SHOW_TEXT:4},node,header});
}

test('header labels reject mid-word breaks even when every glyph fits',()=>{
 for(const [text,split] of [['Repositories',7],['oberth',5],['Upstreams: all',5]]) {
  const measured=label(text,split);
  assert.equal(measured.whole,true);
  assert.equal(measured.breaks.length,1,text);
 }
});
test('header labels allow space wraps including collapsed spaces',()=>{
 for(const collapsedSpace of [false,true]) {
  const measured=label('Theme: color',7,{collapsedSpace});
  assert.equal(measured.whole,true);
  assert.equal(measured.breaks.length,0);
 }
});
test('header labels still reject clipped text',()=>{
 assert.equal(label('Repositories',99,{clipped:true}).whole,false);
});
test('narrow viewport covers 320-999 by ten and breakpoint edges',()=>{
 for(let width=320;width<1000;width+=10)assert.ok(narrowWidths.includes(width),String(width));
 for(const width of [359,360,599,600,759,760,768,999])assert.ok(narrowWidths.includes(width),String(width));
});
