import {test} from 'node:test';
import assert from 'node:assert/strict';
import {pageOverflow} from './page-overflow.mjs';

const box=(className,clientWidth,scrollWidth,{visible=true,overflowX='visible',layout=true,terminal=false}={})=>({className,clientWidth,scrollWidth,overflowX,checkVisibility:()=>visible,matches:()=>layout,closest:()=>terminal});
function page(clientWidth,scrollWidth,...nodes){return {documentElement:{clientWidth,scrollWidth},defaultView:{getComputedStyle:node=>node},querySelectorAll:selector=>{assert.equal(selector,'main,main *');return nodes;}};}

test('page overflow detects a one-pixel excess behind a fitting outer page',()=>{
 assert.deepEqual(pageOverflow(page(303,303,box('runs',277,278))),[{name:'runs',client:277,scroll:278}]);
});
test('page overflow uses client width with a classic scrollbar',()=>{
 assert.deepEqual(pageOverflow(page(303,304)),[{name:'page',client:303,scroll:304}]);
});
test('page overflow catches nested tab scrolling and ignores hidden containers',()=>{
 assert.deepEqual(pageOverflow(page(303,303,box('lens-tabs',277,300),box('runs',0,400,{visible:false}))),[{name:'lens-tabs',client:277,scroll:300}]);
});
test('page overflow accepts exactly fitting containers',()=>{
 assert.deepEqual(pageOverflow(page(303,303,box('runs',277,277),box('lens-tabs',277,277))),[]);
});
test('page overflow catches arbitrary visible scrollers inside main',()=>{
 for(const overflowX of ['auto','scroll'])assert.deepEqual(pageOverflow(page(303,303,box('unlisted-panel',285,316,{overflowX,layout:false}))),[{name:'unlisted-panel',client:285,scroll:316}]);
});
test('page overflow exempts log output only, not ordinary pre scrollers',()=>{
 assert.deepEqual(pageOverflow(page(303,303,box('name',80,200,{layout:false,overflowX:'hidden'}))),[]);
 assert.deepEqual(pageOverflow(page(303,303,box('terminal',285,316,{layout:false,overflowX:'auto',terminal:true}))),[]);
 assert.deepEqual(pageOverflow(page(303,303,box('PRE',285,316,{layout:false,overflowX:'auto'}))),[{name:'PRE',client:285,scroll:316}]);
});
