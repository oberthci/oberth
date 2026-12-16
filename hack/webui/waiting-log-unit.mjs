import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
import {test} from 'node:test';
import vm from 'node:vm';
import {deadline} from './cdp.mjs';

test('waiting log tolerates slow navigation and reads within the browser step',async t=>{
 t.mock.timers.enable({apis:['setTimeout']});
 const source=await readFile(new URL('./waiting-log.mjs',import.meta.url),'utf8');
 const delayed=value=>new Promise(resolve=>setTimeout(()=>resolve(value),20000));
 const budgets=[],closed=[];
 const client={artifacts:'/fixture',events:[],requests:[],
  cdp:async(method,args)=>{
   if(method==='Emulation.setVirtualTimePolicy'&&args.budget)budgets.push(args.budget);
   if(method==='Page.addScriptToEvaluateOnNewDocument'){
    const page={location:{href:'http://fixture.example'},URL,fetch:()=>new Promise(()=>{})};page.window=page;
    vm.runInNewContext(args.source,page);
    page.fetch('/api/runs/'+ 'c'.repeat(32)+'/logs');
    assert.equal(page.waitLog.logs,1,'an initiated log read counts before its response arrives');
   }
  },
  nextEvent:async()=>{},
  loaded:async(path,selector,milliseconds)=>deadline('fixture navigation',()=>delayed(),milliseconds),
  evaluate:expression=>delayed(expression==='waitLog.logs'?0:expression.includes('output=document.querySelector')?
   {logs:2,runs:1,projection:'same',text:'prepare live output',width:100,height:100,notice:''}:
   expression.includes('projection:JSON.stringify(screen.logStep)')?{logs:1,runs:1,projection:'same'}:undefined),
  checkFatal(){},close:async()=>closed.push(true),
 };
 const waitingLog=vm.runInNewContext(source.replace(/^import .+;\n/gm,'').replace('export async function waitingLog','async function waitingLog')+'\nwaitingLog',{
  launch:async()=>client,check:assert.ok,deadline,writeFile:async()=>{},pause:delayed,
  process:{env:{OBERTH_UI_ARTIFACTS:'/fixture'}},
 });
 let done=false,error,result;
 const running=waitingLog().then(value=>{result=value;done=true;},failure=>{error=failure;done=true;});
 for(let i=0;i<60&&!done;i++){await new Promise(setImmediate);t.mock.timers.tick(20000);}
 await running;
 assert.equal(error,undefined,'page readiness must use the outer browser step deadline');
 assert.equal(result.length,2);assert.equal(closed.length,2);
 assert.deepEqual(budgets,[600,600],'settled polling is checked with virtual time');
});
