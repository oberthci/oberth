import {writableCopy} from './writable-copy-unit.mjs';
import {readFile,writeFile,mkdir,mkdtemp,readdir} from 'node:fs/promises';
import {spawnSync} from 'node:child_process';
import {resolve} from 'node:path';
import {check} from './cdp.mjs';
import {fileURLToPath,pathToFileURL} from 'node:url';

// The rules every control list and runner shares. A control changes a target
// that must occur exactly as often as the control says (once unless
// `occurrences`); otherwise the change does nothing and the control protects
// nothing. A control passes only when its own deciding test fails, read from
// the test result line: test output also prints the names of passing tests.

export const uiRoot=new URL('../../internal/api/ui/',import.meta.url);

export function changesOf(control) {
 if(control.changes)return control.changes;
 return control.inject&&control.from===undefined?[]:[control];
}

export function targetProblem(text,change) {
 if(typeof change.from!=='string'||!change.from)return 'missing source text';
 const expected=change.occurrences??1;
 if(!Number.isInteger(expected)||expected<1)return 'invalid occurrence count';
 const found=text.split(change.from).length-1;
 return found===expected?'':(found?'ambiguous':'missing')+' ('+found+' of '+expected+')';
}

export function checkTarget(text,change,label) {
 const problem=targetProblem(text,change);
 if(problem)throw new Error('control target '+problem+': '+label);
}

export function applyTarget(text,change,label) {
 checkTarget(text,change,label);
 return text.replaceAll(change.from,change.to);
}

export function runsDirectly(url) {
 return Boolean(process.argv[1])&&url===pathToFileURL(process.argv[1]).href;
}

// Runs node --test with the TAP reporter, whose result lines testFailed reads.
export function nodeTest(file,{pattern,env=process.env,cwd}={}) {
 const childEnv={...env};delete childEnv.NODE_TEST_CONTEXT;
 const args=['--test','--test-reporter=tap',...(pattern?['--test-name-pattern='+pattern]:[]),file];
 const result=spawnSync(process.execPath,args,{env:childEnv,cwd,encoding:'utf8'});
 return {status:result.status,output:result.stdout+result.stderr};
}

export function testFailed(output,name) {
 return output.split('\n').some(line=>{
  const result=/^\s*not ok \d+ - (.*)$/.exec(line);
  return Boolean(result)&&result[1]===name;
 });
}

// A browser lane reports each failure once on its own result line.
export function laneFailed(output,failure) {
 return output.split('\n').some(line=>line.startsWith('ui-browser: FAIL (')&&line.includes(failure));
}

export function goTestFailed(output,name) {
 return output.split('\n').some(line=>line.trimStart().startsWith('--- FAIL: '+name+' ('));
}

// Runs every control, or those named on the command line. A red control is
// reported and the next one runs, so it hides no other; the exit code is 1.
export async function eachControl(controls,run) {
 for(const control of controls.filter(c=>!process.argv[2]||process.argv.slice(2).includes(c.name))) {
  try {await run(control);}
  catch(error) {process.exitCode=1;console.error('Removal control RED: '+control.name+': '+error.message);}
 }
}

// Runs controls that a unit decides: `test` names the unit, `failure` its test
// and `says` a text its failure must contain. The unit reads the pages relative
// to itself, so it runs in a copy. That the unit passes unchanged is its gate.
export async function runUnitControls(controls,controlRoot=uiRoot) {
 const base=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','unit-controls'),repo=new URL('../../',import.meta.url);
 await mkdir(base,{recursive:true});
 const root=await mkdtemp(base+'/');
 for(const part of ['hack/webui','hack/test-support','internal/api/ui','internal/model'])await writableCopy(new URL(part,repo),resolve(root,part));
 await eachControl(controls,async control=>{
  const file=resolve(root,fileURLToPath(new URL(control.file,controlRoot)).slice(fileURLToPath(repo).length));
  const source=await readFile(file,'utf8');
  await writeFile(file,applyTarget(source,control,control.name));
  try {
   const run=nodeTest(resolve(root,'hack/webui',control.test+'-unit.mjs'),{pattern:'^'+control.failure.replace(/[.*+?^${}()|[\]\\]/g,'\\$&')+'$'});
   await writeFile(resolve(root,control.name+'.log'),run.output);
   check(run.status===1&&testFailed(run.output,control.failure)&&run.output.includes(control.says??''),'removal did not fail its deciding test: '+control.test+'\n'+run.output);
  } finally {await writeFile(file,source);}
  console.log('Removal control passed: '+control.name);
 });
}

export async function runControls(only,controls,results=[]) {
 const root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui',only+'-controls');
 await mkdir(root,{recursive:true});
 const source=resolve('internal/api/ui'),files=await readdir(source);
 const originals=await Promise.all(files.map(file=>readFile(resolve(source,file),'utf8')));
 for(const control of controls) {
  const artifacts=resolve(root,control.name),copy=resolve(artifacts,'ui');
  await mkdir(artifacts,{recursive:true});
  await writableCopy(source,copy);
  for(const change of changesOf(control)) {
   const file=resolve(copy,change.file);
   await writeFile(file,applyTarget(await readFile(file,'utf8'),change,control.name));
  }
  const overlay=resolve(artifacts,'overlay.json');
  await writeFile(overlay,JSON.stringify({Replace:Object.fromEntries(files.map(file=>[resolve(source,file),resolve(copy,file)]))},null,2)+'\n');
  const result=spawnSync('bash',['hack/ui-check.sh','--only='+only],{env:{...process.env,GOFLAGS:(process.env.GOFLAGS||'')+' -overlay='+overlay,OBERTH_UI_ARTIFACTS:artifacts},encoding:'utf8'});
  const output=result.stdout+result.stderr;
  await writeFile(resolve(artifacts,'check.log'),output);
  check(result.status===1&&laneFailed(output,control.failure),'removal did not reach its deciding assertion: '+control.name+'\n'+(output.split('\n').filter(line=>line.startsWith('ui-browser: ')).join('\n')||output));
  for(const [index,file] of files.entries())check(await readFile(resolve(source,file),'utf8')===originals[index],'removal control changed source: '+file);
  results.push({name:control.name,exit:result.status,assertion:control.failure,copy,sourceUnchanged:true});
  console.log('Removal control passed: '+control.name);
 }
 await writeFile(resolve(root,'results.json'),JSON.stringify(results,null,2)+'\n');
}

// Names the browser lane that decides each control of a list, and the
// environment (env) that lane runs with.
export function inLane(only,controls,settings={}) {
 return controls.map(control=>({only,...settings,...control}));
}

export async function runSelectedControls(controls) {
 const resultsByLane=new Map();
 await eachControl(controls,async({only,case:fixture,env={},...control})=>{
  const settings={...env,UIDETAIL_CASE:fixture||undefined};
  const previous=Object.fromEntries(Object.keys(settings).map(key=>[key,process.env[key]]));
  const apply=values=>{for(const [key,value] of Object.entries(values))if(value===undefined)delete process.env[key];else process.env[key]=value;};
  try {
   apply(settings);
   if(!resultsByLane.has(only))resultsByLane.set(only,[]);
   await runControls(only,[control],resultsByLane.get(only));
  } finally {
   apply(previous);
  }
 });
}
