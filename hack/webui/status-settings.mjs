import {check} from './cdp.mjs';
import {designWebData,designWebFixture} from './design-web.mjs';

export async function statusSettings(client) {
 const fixture=designWebData();
 const long='fixture configuration value '.repeat(12);
 fixture.status.settings.push({name:'long setting',value:long,source:'default'});
 fixture.status.parts.push({name:'database',ready:false,display_reason:'Not ready',remedy:'Check the database log.'});
 const source='('+designWebFixture+')('+JSON.stringify(fixture)+')';
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source});
 try{
  for(const [width,height] of [[1480,900],[390,844]])for(const palette of ['light','dark']){
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height,deviceScaleFactor:1,mobile:false});
   await client.loaded('/status','.cfgrow');
   await client.evaluate(`theme("${palette}")`);
   const facts=await client.evaluate(`(()=>{
    const table=document.querySelector('.cfg-table'), scroll=table.closest('.scroll'), row=table.querySelector('.cfgrow:last-child');
    return {settings:table.textContent,title:row.children[1].title,scroll:scroll.scrollWidth,client:scroll.clientWidth,
     overflow:document.documentElement.scrollWidth>innerWidth,remedy:document.querySelector('.part-remedy').textContent,
     failed:document.querySelector('[data-key="runs"]').getAttribute('href')};
   })()`);
   check(facts.title===long&&facts.settings.includes('parallel runs8set'),'long settings keep the complete value and its origin');
   check(facts.remedy==='Check the database log.'&&!facts.overflow,'status remedy is visible and the page fits');
   check(new URL(facts.failed,'http://fixture').searchParams.get('q')==='is:failed-today upstream:*','status failure link selects the current day across all upstreams');
   if(width===390)check(facts.scroll>facts.client,'phone settings scroll inside the card');
  }
  return {viewports:2,themes:2};
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
}
