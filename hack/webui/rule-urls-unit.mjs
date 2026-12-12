import {readFile,readdir} from 'node:fs/promises';
import assert from 'node:assert/strict';
import {test} from 'node:test';
import {legacyURLs} from './rule-assertions.mjs';

test('G11 UI assets have one canonical URL parameter per filter',async()=>{
 const root=new URL('../../internal/api/ui/',import.meta.url),sources={};
 for(const path of await readdir(root))if(path.endsWith('.js'))sources[path]=await readFile(new URL(path,root),'utf8');
 assert.deepEqual(legacyURLs(sources),[]);
});
test('G11 canonical URL fixtures pass; restored translations and aliases fail',()=>{
 for(const [path,good,bad] of [
  ['issues.js','const issueChoice = q => pick(q, ["view", "query"])','const issueChoice = q => pick(q, ["view", "work_status"])'],
  ['issue-views.js','function issueViewState(view) {}','function issueFilterView(choice) {}'],
  ['run-views.js','query.get("repos")','query.get("repo") || query.get("repos")'],
  ['app.js','query.delete("repos")','query.delete("repo")'],
  ['jump.js','"/runs?" + params({repos: repo})','"/runs?" + params({repo: repo})'],
  ['lists.js','"/runs?repos=api"','"/runs?repo=api"'],
 ]){
  assert.deepEqual(legacyURLs({[path]:good}),[]);assert.equal(legacyURLs({[path]:bad})[0].rule,'G11');
 }
});

test('G11 keeps native repo API selection outside Runs navigation',()=>{
 const api='async function get(path){ if(path.startsWith("/api/repos?")) query.has("repo"); }\n';
 const good=api+'function escapeTarget(){\n query.delete("repos");\n}';
 const bad=api+'function escapeTarget(){\n query.delete("repo");\n}';
 assert.deepEqual(legacyURLs({'app.js':good}),[]);
 assert.equal(legacyURLs({'app.js':bad})[0].rule,'G11');
});
