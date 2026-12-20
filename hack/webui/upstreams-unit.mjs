import {uiSource} from '../test-support/ui-source.mjs';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';

const node=()=>({hidden:true,querySelectorAll:()=>[],setAttribute(){},addEventListener(){}});
const writes=new Map(), browser={document:{querySelector:node,addEventListener(){}},window:{addEventListener(){}},
 stored:key=>writes.get(key),storeValue:(key,value)=>writes.set(key,value)};
vm.createContext(browser);
vm.runInContext(await uiSource('upstreams.js')+'\nObject.assign(globalThis,{visibleRepo,visibleIssue});',browser);
test('browser upstream scope narrows repositories and can leave global issues visible',()=>{
 const api='origin/team/api';
 for(const [selection,visible] of [[null,true],[['origin'],true],[['mirror'],false],[[],false]]) {
  vm.runInContext('upstreamSelection='+JSON.stringify(selection),browser);
  assert.equal(browser.visibleRepo(api),visible);
  assert.equal(browser.visibleIssue({repo:api}),visible);
  assert.equal(browser.visibleIssue({upstream:'global'}),selection?.length !== 0);
 }
});
test('header stores its preference and refreshes the mounted list without editing q',()=>{
 let refresh=0;
 browser.screen={changeUpstreams(){refresh++;}};
 browser.chooseUpstreams(['mirror']);
 assert.equal(writes.get('oberth.upstreams'),'["mirror"]');
 assert.equal(refresh,1);
 browser.chooseUpstreams(null);
 assert.equal(writes.get('oberth.upstreams'),null);
});
