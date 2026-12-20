import assert from 'node:assert/strict';
import {test} from 'node:test';
import {ruleLayout} from './rule-layout.mjs';

const facts=()=>({targets:{rows:1},scanned:{attributes:1},rows:[{oneLine:true,beside:true,sideways:false}],regions:[{client:500,scroll:500}],
 labels:Array.from({length:5},()=>({whole:true,breaks:[]})),words:[],messages:[],exposures:[],smallText:[]});
const layout=change=>{const sample=facts();change(sample);return ruleLayout({evaluate:async()=>sample},{path:'/issues/42',width:519});};

test('a page is measured against every rule and the failure names the page',async()=>{
 await layout(()=>{});
 for(const [rule,change] of [
  ['G1',f=>{f.rows[0].oneLine=false;}],['G1',f=>{f.rows[0].beside=false;}],['G2',f=>{f.regions[0].scroll=1000;}],
  ['G3',f=>{f.words=[{text:'invented'}];}],['G4',f=>{f.messages=[{whole:false,text:'reason'}];}],['G4',f=>{f.smallText=[{size:9}];}],
  ['G5',f=>{f.messages=[{whole:true,text:'held for debugging'}];}],['G8',f=>{f.exposures=[{attribute:'title'}];}],['G10',f=>{f.labels[0].whole=false;}],
 ])await assert.rejects(layout(change),new RegExp('UI layout rules .*519.*"rule":"'+rule+'"'),rule);
});
test('a page without measured rows, regions or header labels fails',async()=>{
 for(const change of [f=>{f.targets.rows=0;},f=>{f.regions=[];},f=>{f.labels=[];}])await assert.rejects(layout(change),/UI layout rules .*519.*"rule":"coverage"/);
});
