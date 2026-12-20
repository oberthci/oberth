import {AsyncLocalStorage} from 'node:async_hooks';
import {applyFontSet} from './font-sets.mjs';
import assert from 'node:assert/strict';
import {spawn} from 'node:child_process';
import {mkdir} from 'node:fs/promises';
import {once} from 'node:events';
import {diagnosticURL,loadDiagnostics} from './load-diagnostics.mjs';
import {writeFileSync} from 'node:fs';

export const check = (condition, message) => assert.ok(condition, message);
export const pause = milliseconds => new Promise(resolve => setTimeout(resolve, milliseconds));
const stepScopes=new AsyncLocalStorage(),activeSteps=new Map();
let currentStep='launch browser';
function publishStep() {
 if(process.env.OBERTH_UI_STEP_FILE)writeFileSync(process.env.OBERTH_UI_STEP_FILE,activeSteps.size?[...activeSteps].map(([scope,label])=>scope.name+': '+label).join(' | '):currentStep);
}
export async function withStepScope(name,task,clients) {
 const scope={name,step:name,clients};
 return stepScopes.run(scope,async()=>{
  step(name);
  try {return await task();}
  finally {activeSteps.delete(scope);publishStep();}
 });
}
export function step(label) {
 const scope=stepScopes.getStore();
 if(scope){scope.step=label;activeSteps.set(scope,label);}else currentStep=label;
 publishStep();
}
export async function deadline(label, task, milliseconds=5000) {
 const previous=stepScopes.getStore()?.step||currentStep;
 step(label);
 let timer;
 // Explicit null leaves the wait to ui-check.sh's hard limit for the full step.
 try{return milliseconds===null?await task():await Promise.race([task(),new Promise((_,reject)=>{timer=setTimeout(()=>reject(new Error(label+' timed out')),milliseconds);})]);}
 finally{clearTimeout(timer);step(previous);}
}

export function assertBrowserEvents(events,origin) {
 const errors=events.filter(event=>event.method==='Runtime.exceptionThrown');
 check(!errors.length,'script exceptions '+JSON.stringify(errors));
 const origins=events.filter(event=>event.method==='Network.requestWillBeSent').map(event=>event.params.request.url).filter(url=>!url.startsWith(origin+'/')&&!url.startsWith('data:'));
 check(!origins.length,'external page request');
 return {errors,origins};
}

export async function closeBrowser(browser, exited) {
 check(browser.exitCode===null&&browser.signalCode===null,'browser exited before shutdown');
 await deadline('close browser',async()=>{
  check(browser.kill('SIGKILL'),'browser did not accept termination');
  const [code,signal]=await exited;
  // The disposable test browser may ignore graceful shutdown; observe forced exit.
  check((signal===null&&(code===0||code===137))||(code===null&&signal==='SIGKILL'),'browser exited during shutdown: '+(signal||code));
 });
}

export async function launch(options = {}) {
 const fontSet=options.fontSet||process.env.OBERTH_UI_FONT_SET;
 const artifacts = options.artifacts || process.env.OBERTH_UI_ARTIFACTS;
 await mkdir(artifacts, {recursive:true});
 const token = options.token || 'ui-example-credential';
 const server = spawn(options.binary || process.env.OBERTH_UI_BINARY, ['-test.run=^TestUIExampleServer$', '-test.v'], {
  env:{...process.env,...options.env,OBERTH_UI_EXAMPLE:'127.0.0.1:0',OBERTH_UI_TOKEN:token},stdio:['ignore','pipe','pipe'],
 });
 const serverExit = once(server,'exit');
 let closing = false, browser, pipe;
 try {
  let serverErrors='', serverOutput='';
  server.stderr.on('data',chunk=>{serverErrors=(serverErrors+String(chunk)).slice(-65536);});
  const origin = await new Promise((resolve,reject) => {
   server.stdout.on('data', chunk => {serverOutput=(serverOutput+String(chunk)).slice(-65536);const match=serverOutput.match(/Fixed examples at (http:\/\/127\.0\.0\.1:\d+)\//);if(match)resolve(match[1]);});
   server.once('close', (code,signal) => reject(new Error('example server exited before listening: '+(signal||code)+' '+serverErrors.trim())));
  });
  browser = spawn(process.env.CHROMIUM_BIN, ['--headless','--no-sandbox','--disable-dev-shm-usage','--disable-gpu','--blink-settings=primaryHoverType=2,availableHoverTypes=2,primaryPointerType=4,availablePointerTypes=4','--no-first-run','--no-default-browser-check','--disable-background-networking','--disable-component-update','--disable-sync','--metrics-recording-only','--window-size=1280,900','--remote-debugging-pipe','--user-data-dir='+artifacts+'/profile','about:blank'],{stdio:['ignore','ignore','pipe','pipe','pipe']});
  const browserExit=once(browser,'exit');
  const browserClosed=new Promise(resolve=>browser.once('close',(code,signal)=>resolve(signal||code)));
  let browserErrors='',answered=false;
  browser.stderr.on('data',chunk=>{browserErrors=(browserErrors+String(chunk)).slice(-65536);});
  // DevTools over the browser's own pipe (fd 3 in, fd 4 out), as NUL-terminated JSON. Its
  // WebSocket negotiated permessage-deflate, and Node inflates every message on the shared
  // thread pool: a busy pool (file writes) held each reply after the page had loaded (#2601).
  const [input,output]=[browser.stdio[3],browser.stdio[4]];
  pipe={open:true,close(){pipe.open=false;input.destroy();output.destroy();}};
  let serial=0, fatalError;
  const pending=new Map(), events=[], waiters=[], requests=[];
  const requestTimes=new WeakMap();
  let fail;
  const fatal = new Promise((_,reject)=>{fail=error=>{fatalError=error;reject(error);};});
  fatal.catch(()=>{});
  // A crashed browser answers nothing: fail its lane now instead of waiting for the suite limit.
  const stop=error=>{
   fail(error);
   for(const item of pending.values())item.reject(fatalError);
   pending.clear();
  };
  const closed=()=>{
   if(closing||!pipe.open)return;
   pipe.open=false;
   // A browser that never answered failed to start: name its exit and stderr, not the broken pipe.
   if(!answered)browserClosed.then(status=>stop(new Error('browser exited before listening: '+status+' '+browserErrors.trim())));
   else stop(new Error('browser connection closed'));
  };
  output.on('close',closed);input.on('error',closed);output.on('error',closed);
  let partial='';output.setEncoding('utf8');
  output.on('data',chunk=>{const messages=(partial+chunk).split('\0');partial=messages.pop();for(const message of messages)receive(JSON.parse(message));});
  const write=message=>input.write(JSON.stringify(message)+'\0');
  function receive(value){
   answered=true;
   if(value.id){const item=pending.get(value.id);pending.delete(value.id);if(item)value.error?item.reject(value.error):item.resolve(value.result);return;}
   events.push(value);
   if(value.method==='Page.javascriptDialogOpening'){
    // An unanswered dialog blocks the page and later hangs Browser.close; fail now and name it.
    write({id:++serial,method:'Page.handleJavaScriptDialog',params:{accept:false},...(value.sessionId?{sessionId:value.sessionId}:{})});
    fail(new assert.AssertionError({message:'unexpected '+value.params.type+' dialog: '+value.params.message}));
   }
   if(value.method==='Network.requestWillBeSent'){
    const at=performance.now();requestTimes.set(value,at);
    const request=value.params.request,url=new URL(request.url);
    const leaked=url.href.includes(token)||[...url.searchParams.keys()].some(key=>/token|authorization/i.test(key));
    if(leaked)fail(new assert.AssertionError({message:'credential in a request URL'}));
    requests.push({method:request.method,path:url.pathname,url:leaked?'[redacted]':url.href,at,body:request.postData});
   }
   for(const waiter of [...waiters])if(waiter.method===value.method&&waiter.sessionId===value.sessionId){waiters.splice(waiters.indexOf(waiter),1);waiter.resolve(value.params);}
  }
  const send=(method,params={},sessionId)=>new Promise((resolve,reject)=>{if(!pipe.open){reject(fatalError||new Error('browser connection closed'));return;}const id=++serial;pending.set(id,{resolve,reject});write({id,method,params,...(sessionId?{sessionId}:{})});});
  const {targetId}=await send('Target.createTarget',{url:'about:blank'});
  const {sessionId}=await send('Target.attachToTarget',{targetId,flatten:true});
  const cdp=(method,params={})=>send(method,params,sessionId);
  const nextEvent=method=>{const next=Promise.race([new Promise(resolve=>waiters.push({method,sessionId,resolve})),fatal]);next.catch(()=>{});return next;};
  const evaluate=async expression=>{
   const result=await Promise.race([cdp('Runtime.evaluate',{expression,awaitPromise:true,returnByValue:true}),fatal]);
   if(result.exceptionDetails)throw new Error(JSON.stringify(result.exceptionDetails));
   return result.result.value;
  };
  for(const domain of ['Page','Runtime','Network'])await cdp(domain+'.enable');
  await cdp('Emulation.setTimezoneOverride',{timezoneId:'Europe/Amsterdam'});
  const injection=await cdp('Page.addScriptToEvaluateOnNewDocument',{source:`if(!sessionStorage.getItem('ui-example-initialized')){localStorage.setItem('oberth.token',${JSON.stringify(token)});localStorage.removeItem('oberth.upstreams');sessionStorage.setItem('ui-example-initialized','1');}Date.now=()=>Date.parse('2026-11-16T20:22:00Z');window.uiFetches=[];const nativeFetch=window.fetch;window.fetch=(path,options={})=>{window.uiFetches.push({path:new URL(path,location.href).pathname,credentials:options.credentials,redirect:options.redirect,authorization:Boolean(options.headers?.Authorization)});return nativeFetch(path,options);};`});
  async function loaded(path,selector,milliseconds){
   const started=performance.now(),loopStart=performance.eventLoopUtilization(),firstEvent=events.length;
   const url=diagnosticURL(origin,origin+path);
   let phase='navigate',ready;
   const navigate=async()=>{
    ready=nextEvent('Page.loadEventFired');
    const result=await Promise.race([cdp('Page.navigate',{url:origin+path}),fatal]);
    check(!result?.errorText&&!result?.isDownload,'browser could not navigate to '+url+': '+(result?.errorText||'download'));
   };
   const diagnose=snapshot=>loadDiagnostics({
    snapshot,events,firstEvent,requestTimes,origin,selector,phase,started,now:performance.now(),loopStart,
   });
   // The wait for a late document goes on, so report it once here: the suite limit kills
   // this process without a dump, and a load that passes later must still show the delay.
   const reportLate=async()=>{
    const context=await diagnose(async()=>{throw new Error('no document yet');});
    console.error('ui-browser: no document after 5 s from '+url+' '+JSON.stringify(context));
   };
   try {
    // Page.navigate resolves when the document commits. The browser step owns
    // the wait for that response; the ordinary five seconds measure page readiness.
    if(milliseconds===undefined){
     const late=setTimeout(reportLate,5000);
     try{await deadline('navigate '+url,navigate,null);}finally{clearTimeout(late);}
    }
    await deadline('load '+url,async()=>{
     if(milliseconds!==undefined)await navigate();
     phase='document load';await ready;
     phase='wait for selector';
     await evaluate(`new Promise(resolve=>{const test=()=>{if(!document.querySelector(${JSON.stringify(selector)}))return;observer.disconnect();resolve();};const observer=new MutationObserver(test);observer.observe(document,{subtree:true,childList:true});test();})`);
     phase='apply fonts';if(fontSet)await applyFontSet({cdp,evaluate},fontSet);
    },milliseconds);
   }catch(error){
    const context=await diagnose(expression=>deadline('collect page load diagnostics',()=>evaluate(expression),1000));
    throw new Error(error.message+' '+JSON.stringify(context),{cause:error});
   }
  }
  async function close(){
   if(closing)return;closing=true;
   step('close browser and example server');
   try{await closeBrowser(browser,browserExit);}
   finally{pipe.close();if(browser.exitCode===null&&browser.signalCode===null)browser.kill('SIGKILL');server.kill('SIGTERM');await deadline('close example server',()=>serverExit);}
  }
  const client={artifacts,origin,token,cdp,evaluate,nextEvent,loaded,events,requests,injection,pauseServer:paused=>server.kill(paused?'SIGSTOP':'SIGCONT'),checkFatal:()=>{if(fatalError)throw fatalError;},close};
  stepScopes.getStore()?.clients?.push(client);
  return client;
 }catch(error){closing=true;pipe?.close();browser?.kill('SIGTERM');server.kill('SIGTERM');await serverExit;throw error;}
}
