import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import vm from 'node:vm';
import {test} from 'node:test';

const source=readFileSync(new URL('../../internal/api/ui/theme.js',import.meta.url),'utf8');
const app=readFileSync(new URL('../../internal/api/ui/app.js',import.meta.url),'utf8');
function viewer(saved,dark=false,denied=false,token=false) {
 const values=new Map([...(saved===undefined?[]:[['oberth.theme',saved]]),...(token? [['oberth.token','invented-fixture']]:[])]),listeners={},clicks={},button={glyph:null,replaceChildren(glyph){this.glyph=glyph;},setAttribute(name,value){this[name]=value;},addEventListener:(name,fn)=>clicks[name]=fn};
 const media={matches:dark,addEventListener:(name,fn)=>listeners[name]=fn};
 const document={documentElement:{dataset:{}},querySelector:()=>button,getElementById:id=>({content:{firstElementChild:{cloneNode:()=>id}}}),dispatchEvent(){}};
 const context=vm.createContext({document,matchMedia:()=>media,Event,localStorage:{getItem:key=>{if(denied)throw Error('denied');return values.get(key)??null;},setItem:(key,value)=>{if(denied)throw Error('denied');values.set(key,value);}}});
 vm.runInContext(source,context);
 const binding=app.split('\n').find(line=>line.startsWith('themeButton.addEventListener("click"'));
 assert.ok(binding,'missing application theme click binding');
 vm.runInContext('const themeButton=document.querySelector("#theme");'+binding,context);
 return {values,button,document,click:()=>clicks.click(),choose:value=>vm.runInContext(`theme(${JSON.stringify(value)})`,context),system:dark=>{media.matches=dark;listeners.change?.();}};
}
test('first visit stays light regardless of the system without saving a choice',()=>{
 for(const dark of [false,true]){
  const v=viewer(undefined,dark);assert.equal(v.document.documentElement.dataset.theme,'light');
  assert.equal(v.button['aria-label'],'Theme: light. Switch to dark');assert.equal(v.values.size,0);
  v.system(!dark);assert.equal(v.document.documentElement.dataset.theme,'light');assert.equal(v.values.size,0);
 }
});
test('click toggles the actual theme, remembers it on reload and ignores later system changes',()=>{
 for(const dark of [false,true]){
  const v=viewer(undefined,dark),next='dark';
  v.click();
  assert.equal(v.values.get('oberth.theme'),next);assert.equal(v.button['aria-label'],'Theme: '+next+'. Switch to light');
  v.system(dark);assert.equal(v.document.documentElement.dataset.theme,next);
  assert.equal(viewer(next,dark).document.documentElement.dataset.theme,next);
  v.click();assert.equal(v.button['aria-label'],'Theme: light. Switch to dark');
 }
});
test('removed or unknown stored values default to light without becoming a choice',()=>{
 for(const saved of ['auto','mono','color','unknown',''])for(const dark of [false,true]){
  const v=viewer(saved,dark);assert.equal(v.document.documentElement.dataset.theme,'light');
  v.system(!dark);assert.equal(v.document.documentElement.dataset.theme,'light');
 }
});
test('storage denial still defaults to light and permits an in-page choice',()=>{
 const v=viewer(undefined,false,true);v.system(true);assert.equal(v.button['aria-label'],'Theme: light. Switch to dark');
 v.choose('dark');v.system(false);assert.equal(v.button['aria-label'],'Theme: dark. Switch to light');
});
test('theme bootstrap runs before styles and deferred application scripts',()=>{
 const html=readFileSync(new URL('../../internal/api/ui/index.html',import.meta.url),'utf8');
 const bootstrap=html.indexOf('<script src="/assets/theme.js"></script>');
 assert.ok(bootstrap>=0&&bootstrap<html.indexOf('<link rel="stylesheet"'));
 assert.match(html, /<template id="shape-light"><svg/);
});

test('a saved dark choice stays dark on either system',()=>{
 for(const dark of [false,true]){const v=viewer('dark',dark);assert.equal(v.button['aria-label'],'Theme: dark. Switch to light');v.system(!dark);assert.equal(v.button['aria-label'],'Theme: dark. Switch to light');}
});

test('theme bootstrap no longer subscribes to system changes',()=>{
 assert.doesNotMatch(source,/matchMedia|themeMedia|prefers-color-scheme/);
});

test('painting theme preserves the palette glyph and names the current state',()=>{
 const v=viewer();
 for(const value of ['light','dark']){v.choose(value);assert.equal(v.button.glyph,'shape-'+value);assert.equal(v.button.title,'Theme: '+value);assert.match(v.button['aria-label'],/Switch to/);}
});

 test('bootstrap reserves only a stored-token header and chrome follows explicit theme choices',()=>{
  for(const token of [false,true]){
   const v=viewer(undefined,false,false,token);
   assert.equal(Object.hasOwn(v.document.documentElement.dataset,'uiAuthPending'),token);
   assert.equal(v.button.content,'#282a36');v.choose('dark');assert.equal(v.button.content,'#191a21');
  }
  assert.equal(Object.hasOwn(viewer(undefined,false,true,true).document.documentElement.dataset,'uiAuthPending'),false);
 });
