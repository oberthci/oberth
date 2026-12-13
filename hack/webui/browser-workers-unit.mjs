import {browserWorkers} from './browser-workers.mjs';
import assert from 'node:assert/strict';
import {test} from 'node:test';

const workers=(files,available=12,part='')=>browserWorkers({available,part,read:path=>{if(!(path in files))throw Error('absent');return files[path];}});
test('browser workers respect affinity, fractional quotas and own-CI allocation',()=>{
 assert.equal(workers({}),2);assert.equal(workers({},1),1);
 for(const quota of ['95000 100000','100000 100000','150000 100000'])assert.equal(workers({'/sys/fs/cgroup/cpu.max':quota}),1);
 assert.equal(workers({'/sys/fs/cgroup/cpu.max':'200000 100000'}),2);
 assert.equal(workers({'/sys/fs/cgroup/cpu.max':'max 100000'}),2);
 for(const part of ['ui-0','ui-1'])assert.equal(workers({},12,part),1);
});
test('an ancestor quota and either cgroup-v1 mount can reduce available CPUs',()=>{
 assert.equal(workers({'/proc/self/cgroup':'0::/group/leaf','/sys/fs/cgroup/group/leaf/cpu.max':'max 100000','/sys/fs/cgroup/group/cpu.max':'95000 100000'}),1);
 for(const directory of ['cpu','cpu,cpuacct'])assert.equal(workers({['/sys/fs/cgroup/'+directory+'/cpu.cfs_quota_us']:'95000',['/sys/fs/cgroup/'+directory+'/cpu.cfs_period_us']:'100000'}),1);
 assert.equal(workers({'/sys/fs/cgroup/cpu.max':'invalid input'}),2);
});


test('nested cgroup-v1 quotas include both the process group and its ancestors',()=>{
 for(const directory of ['cpu','cpu,cpuacct'])for(const group of ['team','team/leaf']){
  const files={'/proc/self/cgroup':'4:cpu,cpuacct:/team/leaf',
   ['/sys/fs/cgroup/'+directory+'/'+group+'/cpu.cfs_quota_us']:'95000',
   ['/sys/fs/cgroup/'+directory+'/'+group+'/cpu.cfs_period_us']:'100000'};
  assert.equal(workers(files),1,directory+'/'+group);
 }
});
