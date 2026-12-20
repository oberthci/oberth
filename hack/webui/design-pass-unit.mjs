import {test} from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import {uiSource} from '../test-support/ui-source.mjs';
test('shared popovers clamp to the usable viewport including a classic scrollbar',async()=>{
 const app=await uiSource('app.js'),context=vm.createContext({innerWidth:390,innerHeight:900,document:{documentElement:{clientWidth:373}}});
 vm.runInContext(app.slice(app.indexOf('function placePopover('),app.indexOf('function params(')),context);
 const popup={style:{},getBoundingClientRect:()=>({width:180,height:120})},trigger={getBoundingClientRect:()=>({left:350,bottom:40})};
 context.placePopover(popup,trigger);assert.equal(popup.style.left,'185px');assert.equal(popup.style.top,'44px');
 context.document.documentElement.clientWidth=390;context.placePopover(popup,trigger);assert.equal(popup.style.left,'202px');
});
