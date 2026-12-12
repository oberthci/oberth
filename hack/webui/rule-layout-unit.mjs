import assert from 'node:assert/strict';
import {test} from 'node:test';
import {ruleLayout} from './rule-layout.mjs';

const facts=()=>({targets:{rows:1},rows:[{oneLine:true,beside:true,sideways:false,singleRow:true}],regions:[{client:500,scroll:500}],
 labels:Array.from({length:5},()=>({whole:true,breaks:[]})),words:[],messages:[],counts:[],exposures:[]});
const client=facts=>({evaluate:async()=>facts});

test('input layout checks apply G1/G2/G10 while leaving other rules to the matrix',async()=>{
 const sample=facts();sample.messages=[{whole:false,ellipsis:true,text:'reason'}];sample.exposures=[{attribute:'title'}];
 assert.deepEqual((await ruleLayout(client(sample),{path:'/issues/42',width:519})).failures,[]);
 sample.messages[0].kind='status-chip';await assert.rejects(ruleLayout(client(sample),{path:'/issues/42',width:519}),/UI layout rules/);
 for(const change of [f=>{f.rows[0].oneLine=false;},f=>{f.rows[0].singleRow=false;},f=>{f.regions[0].scroll=1000;},f=>{f.labels[0].whole=false;}]){
  const invalid=facts();change(invalid);await assert.rejects(ruleLayout(client(invalid),{path:'/issues/42',width:519}),/UI layout rules/);
 }
});
test('input layout checks reject empty measurement targets and name the input',async()=>{
 for(const change of [f=>{f.targets.rows=0;},f=>{f.regions=[];},f=>{f.labels=[];}]){
  const invalid=facts();change(invalid);await assert.rejects(ruleLayout(client(invalid),{path:'/issues/42',width:519}),/layout measurement floor.*519/);
 }
});
