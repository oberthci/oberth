import {readFile} from 'node:fs/promises';
import assert from 'node:assert/strict';
import {test} from 'node:test';
import {runWords,stepWords,ruleFailures} from './rule-assertions.mjs';

test('G3 run and step words are closed across the server and UI',async()=>{
 const source=await readFile(new URL('../../internal/stepmodel/enums.go',import.meta.url),'utf8');
 for(const [kind,words] of [['Run',runWords],['Step',stepWords]])assert.deepEqual(
  [...source.matchAll(new RegExp('\\b'+kind+'Status\\s*=\\s*"([^"]+)"','g'))].map(m=>m[1]).sort(),[...words].sort());
});
test('G3 each new pill or row label fails while reason text remains unrestricted',()=>{
 for(const step of [false,true])for(const text of ['invented','held for debugging','assisted']){
  const facts={rows:[],regions:[],messages:[],counts:[],exposures:[],labels:[],words:[{text,step}]};
  assert.equal(ruleFailures(facts)[0].rule,'G3');
  facts.words[0].text='passed';assert.deepEqual(ruleFailures(facts),[]);
 }
});

test('G3 permits the existing held-for-a-fix pill only on a held run header',()=>{
 const facts={rows:[],regions:[],messages:[],counts:[],exposures:[],labels:[],words:[{text:'held for a fix',step:false,held:true}]};
 assert.deepEqual(ruleFailures(facts),[]);
 facts.words[0].held=false;assert.equal(ruleFailures(facts)[0].rule,'G3');
});
