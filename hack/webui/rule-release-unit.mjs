import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import {test} from 'node:test';

test('matrix rejects a stale measured release; removing its guard admits it',async()=>{
 const source=(await readFile(new URL('./rule-checks.mjs',import.meta.url),'utf8')).split('export async function ruleChecks')[1];
 const run=async text=>{
  const facts={};let written=false;
  const client={artifacts:'/fixture',cdp:async()=>({identifier:'fixture'}),loaded:async()=>{},evaluate:async expression=>expression.includes('const closed=')?[{
   palette:'dark',themeControl:'Theme: dark',release:'1',gutter:15,actualGutter:15,menu:true,noticeMeasured:true,closed:facts,open:facts
  }]:undefined};
  const context={ruleViews:[['/runs?view=all','.runs']],ruleWidths:[1440],ruleFonts:[],ruleThemes:[],ruleGutters:[],
   ruleFixtures:async()=>true,destinationCount:async()=>undefined,ruleCoverage:()=>[],ruleFailures:()=>[],
   ruleGeometry:()=>{},headerLabel:()=>{},performance:{now:()=>0},step:()=>{},writeFile:async()=>{written=true;},check:assert.ok,console:{log(){}}};
  vm.createContext(context);vm.runInContext('async function ruleChecks'+text,context);await context.ruleChecks(client);assert.ok(written);
 };
 await assert.rejects(run(source),/did not measure the release label/);
 const withoutGuard=source.replace(/check\(item.release===releaseLabel,[^\n]+/,'');
 assert.notEqual(withoutGuard,source);await assert.doesNotReject(run(withoutGuard));
});
