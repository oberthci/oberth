import {writeFile} from 'node:fs/promises';
import {check,deadline,step} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

export async function milestoneFocus(client) {
 step('milestone keyboard focus through replacement and history');
 const fixture=workspaceFixture(),results=[];
 fixture.milestones.push({id:107,title:'Finished work',state:'open',kind:'milestone'});
 fixture.issues.push({...fixture.issues[0],id:12000,milestone:107,state:'closed'});
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)+`
 window.focusPending=[];window.holdIssueReads=false;window.pickerChanged=false;
 addEventListener('change',event=>{
  if(event.target.matches('.milestone-picker'))pickerChanged=event.isTrusted;
 });
 const focusFetch=fetch;window.fetch=async(path,options)=>{
  const reply=await focusFetch(path,options);
  if(holdIssueReads&&new URL(path,location.href).pathname==='/api/issues')await new Promise(resolve=>focusPending.push(resolve));
  return reply;
 };`});
 const snapshot=()=>client.evaluate(`(()=>{const n=document.activeElement;return {tag:n.tagName,key:n.dataset.key||null,href:n.getAttribute('href'),picker:n.matches('.milestone-picker'),selected:n.getAttribute('aria-current'),value:n.value||null};})()`);
 const key=async(name,code,keyCode)=>{
  const text=name==='Enter'?'\r':name===' '?' ':undefined;
  await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:name,code,windowsVirtualKeyCode:keyCode,text,unmodifiedText:text});
  await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key:name,code,windowsVirtualKeyCode:keyCode});
 };
 const finish=async()=>{
  try{await deadline('milestone read reaches held response',async()=>{while(!await client.evaluate('focusPending.length>0')){}});}catch(error){throw new Error(error.message+' '+JSON.stringify(await client.evaluate(`({search:location.search,active:document.activeElement?.outerHTML,pending:focusPending.length,hold:holdIssueReads})`)));}
  await client.evaluate('holdIssueReads=false;focusPending.splice(0).forEach(resolve=>resolve());screen.reading');
 };
 try {
  for(const width of [1280,375])for(const activation of ['Enter','Space'])for(const [view,id] of [['all',102],['working',102],['closed',107]]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?view='+view+'&upstreams=*','.ms-row');await client.evaluate('screen.reading');
   const rendererPicker=width===375&&process.platform==='darwin';
   if(rendererPicker)await rendererMilestonePicker(client);
   const selector=width===1280?'.ms-row[data-key="'+id+'"]':'.milestone-picker';
   await client.evaluate(`document.querySelector(${JSON.stringify(selector)}).focus();holdIssueReads=true;`);
   const before=await snapshot();
   await key(activation==='Space'?' ':activation,activation,activation==='Space'?32:13);
   if(width===375){
    const index=await client.evaluate(`[...document.querySelector('.milestone-picker').options].findIndex(n=>new URL(n.value,location.href).searchParams.get('milestone')===${JSON.stringify(String(id))})`);
    check(index>0,'keyboard target missing from picker');
    if(rendererPicker&&!await client.evaluate("document.querySelector('.milestone-picker').matches(':open')"))await key('ArrowDown','ArrowDown',40);
    await key('Home','Home',36);for(let i=0;i<index;i++)await key('ArrowDown','ArrowDown',40);await key('Enter','Enter',13);
   }
   const immediate=await snapshot();await finish();
   const after=await snapshot();
   check(await client.evaluate(`new URLSearchParams(location.search).get('milestone')===${JSON.stringify(String(id))}`),'keyboard did not select the target milestone');
   if(width===375)check(await client.evaluate('pickerChanged'),'picker selection must come from a trusted keyboard change');
   await client.evaluate('holdIssueReads=true');
   await client.evaluate(`new Promise(resolve=>{addEventListener('popstate',resolve,{once:true});history.back();})`);
   const backImmediate=await snapshot();await finish();const back=await snapshot();
   await client.evaluate('holdIssueReads=true');
   await client.evaluate(`new Promise(resolve=>{addEventListener('popstate',resolve,{once:true});history.forward();})`);
   const forwardImmediate=await snapshot();await finish();const forward=await snapshot();
   await client.evaluate('refresh(screen)');const reread=await snapshot();
   const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
   await writeFile(`${client.artifacts}/milestone-focus-${width}-${activation}-${view}-${id}.png`,Buffer.from(shot.data,'base64'));
   await client.evaluate(`window.focusNext=[...document.querySelectorAll('a[href],button,select,input')].filter(n=>n.checkVisibility()&&!n.disabled);window.focusExpected=focusNext[focusNext.indexOf(document.activeElement)+1];`);
   await key('Tab','Tab',9);
   const tabContinues=await client.evaluate('document.activeElement===focusExpected');
   const result={width,activation,view,id,before,immediate,after,backImmediate,back,forwardImmediate,forward,reread,tabContinues};
   results.push(result);
   for(const phase of ['immediate','after','backImmediate','back','forwardImmediate','forward','reread']) {
    const actual=result[phase];
    if(phase.endsWith('Immediate')||phase==='immediate') { check(actual.tag==='BODY'||(result.width===375?actual.picker:actual.key===String(result.id)),'unexpected pending focus');continue; }
    check(result.width===375?actual.picker:actual.tag==='A'&&actual.key===String(result.id),
     'milestone keyboard focus lost '+JSON.stringify({width:result.width,activation:result.activation,phase,actual}));
   }
   check(result.tabContinues,'Tab must continue after the chosen milestone control');
  }
  for(const width of [1280,375])for(const action of ['mouse','Enter','Space'])for(const history of [false,true]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?view=all&upstreams=*','.ms-row');await client.evaluate('screen.reading');
   await client.evaluate(`document.querySelector(${JSON.stringify(width===1280?'.ms-row[data-key="102"]':'.milestone-picker')}).focus();holdIssueReads=true;`);
   if(width===375)await client.evaluate(`(()=>{const picker=document.querySelector('.milestone-picker');picker.value=[...picker.options].find(n=>new URL(n.value,location.href).searchParams.get('milestone')==='102').value;picker.dispatchEvent(new Event('change'));})()`);
   else if(action==='mouse') {
    const point=await client.evaluate(`(()=>{const r=document.activeElement.getBoundingClientRect();return {x:r.x+r.width/2,y:r.y+r.height/2};})()`);
    await client.cdp('Input.dispatchMouseEvent',{type:'mousePressed',button:'left',clickCount:1,...point});
    await client.cdp('Input.dispatchMouseEvent',{type:'mouseReleased',button:'left',clickCount:1,...point});
   }else await key(action==='Space'?' ':action,action,action==='Space'?32:13);
   if(history) {
    await finish();check((await snapshot())[width===375?'picker':'key']===(width===375?true:'102'),'mouse or picker selection lost focus');await client.evaluate('holdIssueReads=true');
    await client.evaluate(`new Promise(resolve=>{addEventListener('popstate',resolve,{once:true});history.back();})`);
   }
   await deadline('selection waiting before focus moves',async()=>{while(!await client.evaluate('focusPending.length>0')){}});
   await client.evaluate(`window.focusMoved=document.querySelector('nav a');focusMoved.focus();`);
   await finish();check(await client.evaluate('document.activeElement===focusMoved'),'first paint stole moved focus');
   await client.evaluate('refresh(screen)');check(await client.evaluate('document.activeElement===focusMoved'),'reread stole moved focus');
   await client.evaluate('focusMoved.blur();refresh(screen)');check(await client.evaluate('document.activeElement===document.body'),'focus restoration must be one-shot');
  }
  // A tab or issue link is not a request to return to a milestone control.
  for(const selector of ['.lens-tabs a.working','.issues a.row']) {
   await client.loaded('/issues?view=all&upstreams=*','.ms-row');await client.evaluate('screen.reading');
   await client.evaluate(`document.querySelector(${JSON.stringify(selector)}).focus();document.activeElement.click();true`);await client.evaluate('screen.reading');
   check(await client.evaluate(`!document.activeElement.matches('.ms-row,.milestone-picker')`),'unrelated navigation restored milestone focus');
  }
 }finally{
  await writeFile(client.artifacts+'/milestone-focus.json',JSON.stringify(results,null,2)+'\n');
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 }
 return results;
}

// macOS puts the native select popup outside the DevTools Input target.
async function rendererMilestonePicker(client) {
 await client.cdp('DOM.enable');await client.cdp('CSS.enable');
 const {frameTree}=await client.cdp('Page.getFrameTree');
 const {styleSheetId}=await client.cdp('CSS.createStyleSheet',{frameId:frameTree.frame.id,force:true});
 await client.cdp('CSS.setStyleSheetText',{styleSheetId,text:'.milestone-picker, .milestone-picker::picker(select) { appearance: base-select; }'});
}

export async function clearMilestones(client) {
 if(await client.evaluate(`!!document.querySelector('.milestone-clear')`)){await client.evaluate(`document.querySelector('.milestone-clear').click();screen.reading`);return;}
 const count=await client.evaluate(`document.querySelectorAll('.milestones .ms-row[aria-current=true]').length`);
 for(let index=0;index<count;index++) {
  await client.evaluate(`document.querySelector('.milestones .ms-row[aria-current=true]')?.click()`);
  await client.evaluate('screen.reading');
 }
}
