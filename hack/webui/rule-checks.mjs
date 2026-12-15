import {headerLabel} from './header-labels.mjs';
import {destinationCount} from './rule-counts.mjs';
import {writeFile} from 'node:fs/promises';
import {check,step} from './cdp.mjs';
import {ruleGeometry} from './rule-geometry.mjs';
import {ruleFailures,ruleCoverage} from './rule-assertions.mjs';
import {ruleFixtures} from './rule-fixtures.mjs';

export const ruleWidths=[320,375,700,1000,1440];
export const ruleThemes=['dark','light'];
export const ruleFonts=[['Nimbus Sans','Noto Mono'],['Liberation Sans','Liberation Mono']];
export const ruleGutters=[15,17];
export const ruleViews=[
 ...['all','running','held','failed','passed'].map(view=>['/runs?view='+view,'.runs']),
 ...['all','attention','healthy'].map(view=>['/repos?view='+view,'.repos']),
 ...['all','working','review','blocked','idle','merged','closed'].map(view=>['/issues?view='+view,'.issues']),
 ...['description','activity'].map(tab=>['/issues/42?tab='+tab,'.issue']),
 ...['11111111','22222222','33333333','44444444','23420001'].map(id=>['/runs/'+id+'?view=all','.run-head']),
 ['/status','.server-facts'],['/issues?kind=milestone&view=all','.issues'],
];

export async function ruleChecks(client) {
 const started=performance.now(),results=[],releaseLabel='v0.30.100-rc.12';
 const fixtures=await ruleFixtures(client);
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const ruleFetch=fetch;
  window.fetch=async(path,options)=>{
   const url=new URL(path,location.href),route=url.pathname;
   const response=await ruleFetch(path,options);
   if(route!=='/api/repos'||!response.ok)return response;
   const page=await response.json();
   for(const repo of page.repositories)repo.ssh_identity||={source:'upstream',fingerprint:'SHA256:'+'k'.repeat(43)};
   return new Response(JSON.stringify(page),{status:response.status,headers:response.headers});
  };`});
 try {
  for(const [path,selector] of ruleViews){
   step('UI rules '+path);
   await client.loaded(path,selector);await client.evaluate('screen.reading');
   const totalRows=await destinationCount(client,path,selector);
   await client.evaluate(`(async()=>{
    window.ruleSheet=new CSSStyleSheet();document.adoptedStyleSheets=[ruleSheet];
    // Missing font installations must fail rather than silently using host fallbacks.
    for(const family of ${JSON.stringify(ruleFonts.flat())}){
     const face=new FontFace(family,'local("'+family+'")');await face.load();document.fonts.add(face);
    }
    // Replace generic host fonts in the served styles, retaining all other typography.
    for(const sheet of document.styleSheets)for(const rule of sheet.cssRules){
     const replace=rules=>{for(const r of rules){if(r.cssRules)replace(r.cssRules);if(r.style?.fontFamily)r.style.fontFamily=r.style.fontFamily.replace(/system-ui|sans-serif/g,'var(--rule-sans)').replace(/ui-monospace|(?<!-)monospace/g,'var(--rule-mono)');}};
     replace([rule]);
    }
    for(const panel of document.querySelectorAll('main details'))panel.open=true;
   })()`);
   await client.evaluate('screen.reading');
   for(const width of ruleWidths){
    await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:800,deviceScaleFactor:1,mobile:false});
    const cases=await client.evaluate(`(async()=>{
     const results=[];
     for(const [sans,mono] of ${JSON.stringify(ruleFonts)})for(const gutter of ${JSON.stringify(ruleGutters)})for(const palette of ${JSON.stringify(ruleThemes)}){
      theme(palette);
      ruleSheet.replaceSync(':root{--rule-sans:"'+sans+'";--rule-mono:"'+mono+'";--mono:"'+mono+'" !important;overflow-y:scroll !important;scrollbar-gutter:stable !important;scrollbar-color:auto !important}html::-webkit-scrollbar{width:'+gutter+'px;height:'+gutter+'px}');
      await document.fonts.ready;
      // Status polls may have repainted the short example version since the
      // previous width. Reinstall the fixture after every asynchronous yield.
      document.querySelector('#server .ver').textContent=${JSON.stringify(releaseLabel)};
      // Let the production resize handler fit labels and tabs to the actual font and gutter.
      dispatchEvent(new Event('resize'));
      document.querySelector('#notice').replaceChildren();
      const closed=(${ruleGeometry.toString()})(${JSON.stringify(totalRows)??'undefined'},${headerLabel.toString()});
      showError({reason:'Request refused.',remedy:'Ask an administrator to inspect the repository connection.'});
      const input=document.querySelector('#header-jump input');
      if(input){input.value='42';input.dispatchEvent(new Event('input',{bubbles:true}));}
      const open=(${ruleGeometry.toString()})(${JSON.stringify(totalRows)??'undefined'},${headerLabel.toString()});
      const menu=document.querySelector('.jump-list');
      results.push({palette,themeControl:document.querySelector("#theme").textContent,font:sans,gutter,release:document.querySelector('#server .ver').textContent,closed,open,noticeMeasured:open.messages.some(message=>message.selector==='notice'),menu:!!menu&&menu.checkVisibility(),actualGutter:innerWidth-document.documentElement.clientWidth});
      if(input){input.dispatchEvent(new KeyboardEvent('keydown',{key:'Escape',bubbles:true}));input.value='';}
     }
     return results;
    })()`);
    for(const item of cases){
     check(item.release===releaseLabel,'rule matrix did not measure the release label '+JSON.stringify({path,width,release:item.release}));
     check(item.themeControl==='Theme: '+item.palette,'theme control differs from measured palette');
     check(item.noticeMeasured,'G4 refused request was not measured');
     check(item.actualGutter===item.gutter,'rule matrix did not install its scrollbar '+JSON.stringify({path,width,...item}));
     check(item.menu,'rule matrix did not open jump suggestions '+JSON.stringify({path,width,palette:item.palette}));
     const {closed,open,...context}=item;
     const coverage=[...ruleCoverage(closed,path,{production:true}),...ruleCoverage(open,path,{production:true})];
     check(!coverage.length,'rule measurement floor '+JSON.stringify({path,width,...context,coverage}));
     results.push({path,width,...context,failures:[...ruleFailures(closed).map(f=>({state:'closed',...f})),...ruleFailures(open).map(f=>({state:'open',...f}))]});
    }
   }
  }
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.clearDeviceMetricsOverride');
  await client.loaded('/runs','#main');await client.evaluate('theme("dark")');
 }
 const seconds=(performance.now()-started)/1000;
 await writeFile(client.artifacts+'/rule-checks.json',JSON.stringify({seconds,fixtures,results},null,2)+'\n');
 const failures=results.flatMap(({failures,...context})=>failures.map(f=>({...context,...f})));
 step('UI rule matrix: '+seconds.toFixed(2)+'s ('+results.length+' cases, '+failures.length+' findings)');
 check(!failures.length,'UI rules: '+JSON.stringify(failures.slice(0,12))+'; all findings in rule-checks.json');
 return {seconds,cases:results.length};
}
