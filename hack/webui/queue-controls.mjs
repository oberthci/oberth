import {writableCopy} from './writable-copy-unit.mjs';
import {readFile,writeFile,mkdir} from 'node:fs/promises';
import {resolve} from 'node:path';
import {spawnSync} from 'node:child_process';
import assert from 'node:assert/strict';

const root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','queue-controls');
const source=await readFile(new URL('./check.mjs',import.meta.url),'utf8');
const controls=[
 {name:'lost-lane',from:'result.issueLease=await checked("issueLease", client=>issueLease(client));',to:'result.issueLease=undefined;',test:'full, behavior-only and empty selection retain all checks and artifacts',failure:'complete inventory'},
 {name:'swallowed-failure',from:'failures.push({name,message:error?.message||String(error),stack:error?.stack});',to:'',test:'all failed lanes are printed once even when the main lane fails',failure:'a failing lane must keep the exit nonzero'},
 {name:'audit-union',from:'requests.push(...owned.requests);',to:'',test:'isolated lanes retain the existing cumulative read-only audit',failure:'late mutations from issueTabs reach the audit'},
];
for(const control of controls){
 const directory=resolve(root,control.name);await mkdir(directory,{recursive:true});
 await writableCopy(new URL('.',import.meta.url),directory);
 assert.equal(source.split(control.from).length,2,'control target '+control.name);
 await writeFile(directory+'/check.mjs',source.replace(control.from,control.to));
 const env={...process.env};delete env.NODE_TEST_CONTEXT;
 const result=spawnSync(process.execPath,['--test','--test-name-pattern=^'+control.test+'$',directory+'/check-unit.mjs'],{env,encoding:'utf8'});
 const output=result.stdout+result.stderr;await writeFile(directory+'/check.log',output);
 assert.equal(result.status,1,'control survived '+control.name);assert.ok(output.includes(control.failure),output);
 assert.equal(await readFile(new URL('./check.mjs',import.meta.url),'utf8'),source,'control changed source');
 console.log('Removal control passed: '+control.name);
}
