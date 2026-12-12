import {cp,chmod,lstat,readdir,mkdtemp,writeFile,readFile,rm} from 'node:fs/promises';
import {join} from 'node:path';
import {tmpdir} from 'node:os';
import assert from 'node:assert/strict';
import {test} from 'node:test';

export async function writableCopy(source,destination) {
 await cp(source,destination,{recursive:true});
 async function writable(directory) {
  await chmod(directory,0o700);
  for(const entry of await readdir(directory,{withFileTypes:true})) {
   const path=join(directory,entry.name);
   if(entry.isDirectory())await writable(path);
   else if(entry.isFile())await chmod(path,0o600|((await lstat(path)).mode&0o100));
  }
 }
 await writable(destination);
}

test('fixture copies are writable without changing a read-only source',async()=>{
 const root=await mkdtemp(join(tmpdir(),'writable-copy-')),source=join(root,'source'),destination=join(root,'copy');
 try {
  await cp(new URL('./suite-budget.sh',import.meta.url),source);
  await chmod(source,0o400);
  const directory=join(root,'input');
  const {mkdir}=await import('node:fs/promises');await mkdir(directory);await cp(source,join(directory,'file'));await chmod(directory,0o500);
  try {
   await writableCopy(directory,destination);
   assert.equal((await lstat(join(destination,'file'))).mode&0o777,0o600);
   await writeFile(join(destination,'file'),'changed');
   assert.equal((await lstat(join(directory,'file'))).mode&0o777,0o400);
   assert.notEqual(await readFile(source,'utf8'),'changed');
  } finally {await chmod(directory,0o700);}
 } finally {await rm(root,{recursive:true});}
});
