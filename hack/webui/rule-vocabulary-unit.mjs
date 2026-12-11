import {readFile,readdir} from 'node:fs/promises';
import assert from 'node:assert/strict';
import {test} from 'node:test';
import * as rules from './rule-assertions.mjs';

test('G5 canonical vocabulary rejects held synonyms and issue Agent aliases',()=>{
 assert.equal(typeof rules.vocabularyFailures,'function');
 assert.deepEqual(rules.vocabularyFailures({fixture:'held for a fix · Agent · Agents'},{issues:true,rendered:true}),[]);
 for(const word of ['held for debugging','debugging hold'])assert.ok(rules.vocabularyFailures({fixture:word}).some(f=>f.canonical==='held for a fix'));
 for(const word of ['Holder','Assignee','Account','HOLDERS','assignees','accounts'])assert.ok(rules.vocabularyFailures({fixture:word},{issues:true,rendered:true}).some(f=>f.canonical==='Agent'),word);
 assert.deepEqual(rules.vocabularyFailures({fixture:'class: "holder", account: agent.account'},{issues:true}),[],'wire fields and CSS names are not UI labels');
 assert.deepEqual(rules.vocabularyFailures({fixture:'Account'}),[],'Agent naming belongs to issue views');
});
test('G5 issue UI assets use Agent for the same fact',async()=>{
 const root=new URL('../../internal/api/ui/',import.meta.url),sources={};
 for(const name of await readdir(root))if(name.endsWith('.js')&&(name.startsWith('issue')||name==='milestones.js'))sources[name]=await readFile(new URL(name,root),'utf8');
 assert.deepEqual(rules.vocabularyFailures(sources,{issues:true}),[]);
});
