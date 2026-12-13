import {writableCopy} from './writable-copy-unit.mjs';
import {readFile,writeFile,mkdir,readdir} from 'node:fs/promises';
import {spawnSync} from 'node:child_process';
import {resolve} from 'node:path';
import {check} from './cdp.mjs';

export async function runControls(only,controls) {
 const root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui',only+'-controls');
 await mkdir(root,{recursive:true});
 const source=resolve('internal/api/ui'),files=await readdir(source);
 const originals=await Promise.all(files.map(file=>readFile(resolve(source,file),'utf8')));
 const results=[];
 for(const control of controls) {
  const artifacts=resolve(root,control.name),copy=resolve(artifacts,'ui');
  await mkdir(artifacts,{recursive:true});
  await writableCopy(source,copy);
  for(const change of control.changes||[control]) {
   const file=resolve(copy,change.file),text=await readFile(file,'utf8');
   check(text.split(change.from).length===2,'control target missing or ambiguous: '+control.name);
   await writeFile(file,text.replace(change.from,change.to));
  }
  const overlay=resolve(artifacts,'overlay.json');
  await writeFile(overlay,JSON.stringify({Replace:Object.fromEntries(files.map(file=>[resolve(source,file),resolve(copy,file)]))},null,2)+'\n');
  const result=spawnSync('bash',['hack/ui-check.sh','--only='+only],{env:{...process.env,GOFLAGS:(process.env.GOFLAGS||'')+' -overlay='+overlay,OBERTH_UI_ARTIFACTS:artifacts},encoding:'utf8'});
  const output=result.stdout+result.stderr;
  await writeFile(resolve(artifacts,'check.log'),output);
  check(result.status===1&&output.includes(control.failure),'removal did not reach its deciding assertion: '+control.name+'\n'+output);
  for(const [index,file] of files.entries())check(await readFile(resolve(source,file),'utf8')===originals[index],'removal control changed source: '+file);
  results.push({name:control.name,exit:result.status,assertion:control.failure,copy,sourceUnchanged:true});
  console.log('Removal control passed: '+control.name);
 }
 await writeFile(resolve(root,'results.json'),JSON.stringify(results,null,2)+'\n');
}

export async function runSelectedControls(controls) {
 for(const {only,case:fixture,...control} of controls.filter(c=>!process.argv[2]||process.argv.slice(2).includes(c.name))) {
  const previous=process.env.UIDETAIL_CASE;
  try {
   if(fixture)process.env.UIDETAIL_CASE=fixture;else delete process.env.UIDETAIL_CASE;
   await runControls(only,[control]);
  } finally {
   if(previous===undefined)delete process.env.UIDETAIL_CASE;else process.env.UIDETAIL_CASE=previous;
  }
 }
}
