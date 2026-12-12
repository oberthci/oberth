import {cp,chmod,lstat,readdir} from 'node:fs/promises';
import {join} from 'node:path';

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

