import {check} from './cdp.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

export async function priorityFocus(client) {
 const results=[],injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(workspaceFixture())});
 try {
  for(const [width,activation] of [[1280,'Enter'],[1280,'Space'],[320,'change']]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?upstreams=*','.priority-toggle');await client.evaluate('screen.reading');
   const selector=width===1280?'.priority-toggle':'.priority-picker';
   await client.evaluate(`document.querySelector(${JSON.stringify(selector)}).focus()`);
   if(activation==='change') {
    await client.evaluate(`(()=>{const picker=document.querySelector('.priority-picker');picker.selectedIndex=2;picker.dispatchEvent(new Event('change',{bubbles:true}));})()`);
   } else {
    const key=activation==='Space'?' ':'Enter',keyCode=activation==='Space'?32:13,text=activation==='Space'?' ':'\r';
    await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key,code:activation,windowsVirtualKeyCode:keyCode,text});
    await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key,code:activation,windowsVirtualKeyCode:keyCode});
   }
   await client.evaluate('screen.reading');
   check(await client.evaluate(`new URLSearchParams(location.search).get('priority')==='medium'`),'keyboard priority selection lost');
   for(const phase of ['selection','refresh','back','forward']) {
    if(phase==='refresh')await client.evaluate('refresh(screen)');
    if(phase==='back'||phase==='forward') {
     await client.evaluate(`new Promise(resolve=>{addEventListener('popstate',resolve,{once:true});history.${phase}();})`);
     await client.evaluate('screen.reading');
    }
    const focused=await client.evaluate(`({matches:document.activeElement.matches(${JSON.stringify(selector)}),text:(document.activeElement.querySelector('.priority-name')||document.activeElement).textContent.slice(0,100),tag:document.activeElement.tagName})`);
    check(focused.matches&&(width===320||focused.text==='High'),'priority focus lost '+JSON.stringify({width,activation,phase,focused}));
    results.push({width,activation,phase,focused});
   }
   await client.evaluate(`window.priorityNext=[...document.querySelectorAll('a[href],button,select,input')].filter(n=>n.checkVisibility()&&!n.disabled);window.priorityExpected=priorityNext[priorityNext.indexOf(document.activeElement)+1];`);
   await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Tab',code:'Tab',windowsVirtualKeyCode:9});
   await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key:'Tab',code:'Tab',windowsVirtualKeyCode:9});
   check(await client.evaluate('document.activeElement===priorityExpected'),'Tab must continue after the priority filter');
  }
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
 }
 return results;
}
