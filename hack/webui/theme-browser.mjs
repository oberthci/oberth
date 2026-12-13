import {check} from './cdp.mjs';

export async function themeBehavior(client){
 const results=[];
 try{
  for(const saved of [null,'light','dark','auto','mono','color','unknown'])for(const system of ['light','dark']){
   await client.cdp('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:system}]});
   const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
    ${saved===null?'localStorage.removeItem("oberth.theme")':`localStorage.setItem("oberth.theme",${JSON.stringify(saved)})`};
    window.themeBeforeStyle=[];
    new MutationObserver(records=>{for(const r of records)for(const n of r.addedNodes)if(n.matches?.('link[rel="stylesheet"]'))themeBeforeStyle.push(document.documentElement.dataset.theme);}).observe(document,{subtree:true,childList:true});`});
   try{
    await client.loaded('/runs','.runs a.row');
    const expected=['light','dark'].includes(saved)?saved:system;
    const facts=await client.evaluate('({theme:document.documentElement.dataset.theme,label:document.querySelector("#theme").textContent,before:themeBeforeStyle,saved:localStorage.getItem("oberth.theme")})');
    check(facts.theme===expected&&facts.label==='Theme: '+expected&&facts.before.length===4&&facts.before.every(value=>value===expected),'theme differs before style/first paint '+JSON.stringify({saved,system,facts}));
    check(facts.saved===saved,'initial render must not save a choice '+JSON.stringify(facts));
    const other=system==='dark'?'light':'dark';
    await client.cdp('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:other}]});
    const changed=['light','dark'].includes(saved)?saved:other;
    await client.evaluate(`new Promise(resolve=>{const test=()=>{if(document.documentElement.dataset.theme===${JSON.stringify(changed)}){observer.disconnect();resolve();}};const observer=new MutationObserver(test);observer.observe(document.documentElement,{attributes:true});test();})`);
    check(await client.evaluate(`document.querySelector('#theme').textContent==='Theme: '+${JSON.stringify(changed)}`),'system change left a stale theme label');
    await client.evaluate('document.querySelector("#theme").click()');
    const clicked=changed==='dark'?'light':'dark';
    check(await client.evaluate(`document.documentElement.dataset.theme===${JSON.stringify(clicked)}&&localStorage.getItem('oberth.theme')===${JSON.stringify(clicked)}&&document.querySelector('#theme').textContent==='Theme: '+${JSON.stringify(clicked)}`),'click did not switch and save the actual theme');
    results.push({saved,system,expected,changed,clicked,...facts});
   }finally{await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
   await client.loaded('/runs','.runs a.row');
   check(await client.evaluate(`document.documentElement.dataset.theme===localStorage.getItem('oberth.theme')`),'reload lost the saved theme');
  }
 }finally{
  await client.cdp('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:'light'},{name:'prefers-reduced-motion',value:'reduce'}]});
  await client.evaluate('theme("light")');
 }
 return results;
}
