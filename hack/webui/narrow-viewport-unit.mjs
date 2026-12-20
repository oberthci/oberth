import assert from 'node:assert/strict';
import {test} from 'node:test';
import vm from 'node:vm';
import {headerRoom} from './narrow-viewport.mjs';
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
