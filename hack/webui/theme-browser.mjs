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
    const expected=['light','dark'].includes(saved)?saved:'light';
    const facts=await client.evaluate('({theme:document.documentElement.dataset.theme,label:document.querySelector("#theme").getAttribute("aria-label"),before:themeBeforeStyle,saved:localStorage.getItem("oberth.theme")})');
    check(facts.theme===expected&&facts.label==='Theme: '+expected&&facts.before.length===4&&facts.before.every(value=>value===expected),'theme differs before style/first paint '+JSON.stringify({saved,system,facts}));
    check(facts.saved===saved,'initial render must not save a choice '+JSON.stringify(facts));
    const other=system==='dark'?'light':'dark';
    await client.cdp('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:other}]});
    const changed=['light','dark'].includes(saved)?saved:'light';
    await client.evaluate(`new Promise(resolve=>{const test=()=>{if(document.documentElement.dataset.theme===${JSON.stringify(changed)}){observer.disconnect();resolve();}};const observer=new MutationObserver(test);observer.observe(document.documentElement,{attributes:true});test();})`);
    check(await client.evaluate(`document.querySelector('#theme').getAttribute("aria-label")==='Theme: '+${JSON.stringify(changed)}`),'system change left a stale theme label');
    await client.evaluate('document.querySelector("#theme").click()');
    const clicked=changed==='dark'?'light':'dark';
    check(await client.evaluate(`document.documentElement.dataset.theme===${JSON.stringify(clicked)}&&localStorage.getItem('oberth.theme')===${JSON.stringify(clicked)}&&document.querySelector('#theme').getAttribute("aria-label")==='Theme: '+${JSON.stringify(clicked)}`),'click did not switch and save the actual theme');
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

// Measure actual foregrounds over their painted ancestors, including alpha and
// disabled controls. The empty-agent dash is the one existing text exemption.
export async function themeContrast(client) {
 const result=await client.evaluate(`(()=>{
  const canvas=document.createElement('canvas'),ctx=canvas.getContext('2d',{willReadFrequently:true});canvas.width=canvas.height=1;
  const rgba=value=>{ctx.clearRect(0,0,1,1);ctx.fillStyle=value;ctx.fillRect(0,0,1,1);const c=[...ctx.getImageData(0,0,1,1).data];c[3]/=255;return c;};
  const foreground=(node,value)=>{const color=rgba(value);for(let p=node;p;p=p.parentElement)color[3]*=Number(getComputedStyle(p).opacity);return color;};
  const over=(a,b)=>a.slice(0,3).map((v,i)=>v*a[3]+b[i]*(1-a[3]));
  const lum=c=>c.reduce((sum,v,i)=>{v/=255;return sum+(v<=.04045?v/12.92:((v+.055)/1.055)**2.4)*[.2126,.7152,.0722][i];},0);
  const ratio=(a,b)=>{const x=lum(a),y=lum(b);return (Math.max(x,y)+.05)/(Math.min(x,y)+.05);};
  const background=n=>{const parents=[];for(let p=n;p;p=p.parentElement)parents.unshift(p);return parents.reduce((b,p)=>over(rgba(getComputedStyle(p).backgroundColor),b),[255,255,255]);};
  const pairs=new Map(),failures=[],bars=[],glyphs=[],controls=[],indicators=[];let exempt=0;
  for(const n of document.querySelectorAll('body *')){
   if(!n.checkVisibility({opacityProperty:true,visibilityProperty:true}))continue;
   const text=[...n.childNodes].filter(c=>c.nodeType===3).map(c=>c.textContent.trim()).join('');
   const placeholder=n.matches('input[placeholder]')&&!n.value;
   if(!text&&!n.matches('input,select')&&!placeholder)continue;
   if(n.closest('.agent.none')&&text==='—'&&document.documentElement.dataset.theme==='dark'){exempt++;continue;}
   const style=getComputedStyle(n),bg=background(n),fg=foreground(n,placeholder?getComputedStyle(n,'::placeholder').color:style.color);
   const r=ratio(over(fg,bg),bg),key=JSON.stringify([fg,bg]);
   if(!pairs.has(key))pairs.set(key,{ratio:r,foreground:fg,background:bg,where:n.tagName+'.'+n.className,sample:(text||n.placeholder||n.value).slice(0,60)});
   if(r<4.5)failures.push({ratio:r,where:n.tagName+'.'+n.className,sample:(text||n.placeholder||n.value).slice(0,60)});
  }
  for(const n of document.querySelectorAll('.terminal > pre')){
   const style=getComputedStyle(n,'::highlight(log-error)'),bg=over(rgba(style.backgroundColor),background(n)),r=ratio(rgba(style.color).slice(0,3),bg);
   pairs.set('log-error',{ratio:r,where:'::highlight(log-error)',sample:'log error'});
   if(r<4.5)failures.push({ratio:r,where:'::highlight(log-error)'});
  }
  for(const n of document.querySelectorAll('input[type="search"],.list-filter kbd'))if(n.checkVisibility()){
   const style=getComputedStyle(n),bg=background(n),border=ratio(over(rgba(style.borderTopColor),bg),bg);
   const outside=background(n.parentElement);
   const outline=n.matches(':focus-visible')?ratio(over(rgba(style.outlineColor),outside),outside):null;
   controls.push({where:n.tagName,border,outline});
   if(parseFloat(style.borderTopWidth)<1||style.borderTopStyle==='none'||n.matches('input')&&border<3||outline!==null&&outline<3)failures.push({where:n.tagName,border,outline});
  }
  for(const n of document.querySelectorAll('.bar'))if(n.checkVisibility()){
   const r=ratio(rgba(getComputedStyle(n).backgroundColor).slice(0,3),background(n.parentElement));bars.push({kind:n.className,ratio:r});
   if(r<3)failures.push({ratio:r,where:n.className});
  }
  for(const n of document.querySelectorAll('.mark,.step-icon,.done-bar i,.milestone-bar i,.agent.offline .vendor-glyph'))if(n.checkVisibility()){
   const segment=n.matches('i'),style=getComputedStyle(n),bg=background(segment?n.parentElement.parentElement:n.parentElement);
   const color=foreground(n,segment?style.backgroundColor:style.color),r=ratio(over(color,bg),bg);
   indicators.push({where:n.className.baseVal??n.className,ratio:r});
   if(r<3)failures.push(indicators.at(-1));
  }
  for(const n of document.querySelectorAll('header #theme svg,header #upstream-toggle svg'))if(n.checkVisibility()){
   const symbol=n.querySelector('path')||n,paint=getComputedStyle(symbol),stroke=paint.fill==='none',fg=foreground(symbol,stroke?paint.stroke:paint.fill),surfaces=[background(n),background(n.closest('header'))];
   fg[3]*=Number(stroke?paint.strokeOpacity:paint.fillOpacity);
   const r=Math.min(...surfaces.map(bg=>ratio(over(fg,bg),bg))),where=n.parentElement.id;
   glyphs.push({where,ratio:r});if(r<3)failures.push({ratio:r,where});
  }
  return {palette:document.documentElement.dataset.theme,pairs:[...pairs.values()],bars,glyphs,controls,indicators,exempt,failures};
 })()`);
 check(!result.failures.length,'theme contrast below its minimum '+JSON.stringify(result));
 return result;
}
