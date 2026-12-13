import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import vm from 'node:vm';
import {test} from 'node:test';

const source=readFileSync(new URL('../../internal/api/ui/theme.js',import.meta.url),'utf8');
const app=readFileSync(new URL('../../internal/api/ui/app.js',import.meta.url),'utf8');
function viewer(saved,dark=false,denied=false) {
 const values=new Map(saved===undefined?[]:[['oberth.theme',saved]]),listeners={},clicks={},button={textContent:'',addEventListener:(name,fn)=>clicks[name]=fn};
 const media={matches:dark,addEventListener:(name,fn)=>listeners[name]=fn};
 const document={documentElement:{dataset:{}},querySelector:()=>button,dispatchEvent(){}};
 const context=vm.createContext({document,matchMedia:()=>media,Event,localStorage:{getItem:key=>{if(denied)throw Error('denied');return values.get(key)??null;},setItem:(key,value)=>{if(denied)throw Error('denied');values.set(key,value);}}});
 vm.runInContext(source,context);
 const binding=app.split('\n').find(line=>line.startsWith('themeButton.addEventListener("click"'));
 assert.ok(binding,'missing application theme click binding');
 vm.runInContext('const themeButton=document.querySelector("#theme");'+binding,context);
 return {values,button,document,click:()=>clicks.click(),choose:value=>vm.runInContext(`theme(${JSON.stringify(value)})`,context),system:dark=>{media.matches=dark;listeners.change();}};
}
test('first visit follows light/dark system and updates while open without saving a choice',()=>{
 for(const dark of [false,true]){
  const v=viewer(undefined,dark);assert.equal(v.document.documentElement.dataset.theme,dark?'dark':'light');
  assert.equal(v.button.textContent,'Theme: '+(dark?'dark':'light'));assert.equal(v.values.size,0);
  v.system(!dark);assert.equal(v.document.documentElement.dataset.theme,dark?'light':'dark');assert.equal(v.values.size,0);
 }
});
test('click toggles the actual theme, remembers it on reload and ignores later system changes',()=>{
 for(const dark of [false,true]){
  const v=viewer(undefined,dark),next=dark?'light':'dark';
  v.click();
  assert.equal(v.values.get('oberth.theme'),next);assert.equal(v.button.textContent,'Theme: '+next);
  v.system(dark);assert.equal(v.document.documentElement.dataset.theme,next);
  assert.equal(viewer(next,dark).document.documentElement.dataset.theme,next);
  v.click();assert.equal(v.button.textContent,'Theme: '+(dark?'dark':'light'));
 }
});
test('removed or unknown stored values follow the system without becoming a choice',()=>{
 for(const saved of ['auto','mono','color','unknown',''])for(const dark of [false,true]){
  const v=viewer(saved,dark);assert.equal(v.document.documentElement.dataset.theme,dark?'dark':'light');
  v.system(!dark);assert.equal(v.document.documentElement.dataset.theme,dark?'light':'dark');
 }
});
test('storage denial still permits system changes and an in-page choice',()=>{
 const v=viewer(undefined,false,true);v.system(true);assert.equal(v.button.textContent,'Theme: dark');
 v.choose('light');v.system(true);assert.equal(v.button.textContent,'Theme: light');
});
test('theme bootstrap runs before styles and deferred application scripts',()=>{
 const html=readFileSync(new URL('../../internal/api/ui/index.html',import.meta.url),'utf8');
 const bootstrap=html.indexOf('<script src="/assets/theme.js"></script>');
 assert.ok(bootstrap>=0&&bootstrap<html.indexOf('<link rel="stylesheet"'));
 assert.ok(html.includes('id="theme" type="button">Theme</button>'));
});
