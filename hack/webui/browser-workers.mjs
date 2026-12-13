import {availableParallelism} from 'node:os';
import {readFileSync} from 'node:fs';

// CFS quotas can be smaller than the affinity mask reported by Node.
export function browserWorkers({available=availableParallelism(),read=path=>readFileSync(path,'utf8'),part=process.env.BROWSER_PART}={}) {
 const text=path=>{try{return read(path).trim();}catch{return '';}};
 const quotas=[];
 const quota=(raw,period)=>{
  const value=Number(raw),interval=Number(period);
  if(value>0&&interval>0)quotas.push(value/interval);
 };
 const v2=new Set(['/sys/fs/cgroup']),v1=new Set(['/sys/fs/cgroup/cpu','/sys/fs/cgroup/cpu,cpuacct']);
 const hierarchy=(directories,base,group)=>{
  const parts=group.split('/').filter(Boolean);
  while(parts.length){directories.add(base+'/'+parts.join('/'));parts.pop();}
 };
 for(const row of text('/proc/self/cgroup').split('\n')){
  const [id,controllers,group]=row.split(':');
  if(!group?.startsWith('/'))continue;
  if(id==='0'&&controllers==='')hierarchy(v2,'/sys/fs/cgroup',group);
  else if(controllers.split(',').includes('cpu'))for(const base of ['/sys/fs/cgroup/cpu','/sys/fs/cgroup/cpu,cpuacct'])hierarchy(v1,base,group);
 }
 for(const directory of v2)quota(...text(directory+'/cpu.max').split(/\s+/));
 for(const directory of v1)quota(text(directory+'/cpu.cfs_quota_us'),text(directory+'/cpu.cfs_period_us'));
 // The two own-CI parts are allocated 950m, including hosts hiding quota files.
 if(/^ui-[01]$/.test(part||''))quotas.push(.95);
 return Math.max(1,Math.min(2,Math.floor(available),...quotas.map(Math.floor)));
}
