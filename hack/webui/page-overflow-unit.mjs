import {test} from 'node:test';
import assert from 'node:assert/strict';
import {pageOverflow} from './page-overflow.mjs';

const box=(className,clientWidth,scrollWidth,visible=true)=>({className,clientWidth,scrollWidth,checkVisibility:()=>visible});
function page(clientWidth,scrollWidth,...nodes){return {documentElement:{clientWidth,scrollWidth},querySelectorAll:selector=>{assert.equal(selector,'main,.runs,.repos,.issues,.lens-tabs');return nodes;}};}

test('page overflow detects a one-pixel excess behind a fitting outer page',()=>{
 assert.deepEqual(pageOverflow(page(303,303,box('runs',277,278))),[{name:'runs',client:277,scroll:278}]);
});
test('page overflow uses client width with a classic scrollbar',()=>{
 assert.deepEqual(pageOverflow(page(303,304)),[{name:'page',client:303,scroll:304}]);
});
test('page overflow catches nested tab scrolling and ignores hidden containers',()=>{
 assert.deepEqual(pageOverflow(page(303,303,box('lens-tabs',277,300),box('runs',0,400,false))),[{name:'lens-tabs',client:277,scroll:300}]);
});
test('page overflow accepts exactly fitting containers',()=>{
 assert.deepEqual(pageOverflow(page(303,303,box('runs',277,277),box('lens-tabs',277,277))),[]);
});
