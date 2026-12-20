import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {designWebData,designWebFixture} from './design-web.mjs';
import {runActionProtection} from './run-action-protection.mjs';
import {runKeyboardProtection} from './run-keyboard-protection.mjs';
import {renderedStatusExplanation, renderedTextContrast} from './rendered-guards.mjs';

export async function captures(client) {
 await runActionProtection(client);
 await runKeyboardProtection(client);
 await renderedStatusExplanation(client);
 const source='('+designWebFixture+')('+JSON.stringify(designWebData())+')';
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source});
 const files=[];
 try {
  for(const [width,height] of [[1480,900],[390,844]])for(const mode of ['light','dark']){
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height,deviceScaleFactor:1,mobile:false});
   for(const [path,selector] of [['/runs','.runs-table .row'],['/issues','.issues-table .row'],['/repos','.repos-table .row'],['/status','.cfgrow'],['/runs/22222222','.loghead'],['/issues/42','.issue-head']]){
    await client.loaded(path,selector);
    await client.evaluate(`theme("${mode}");document.fonts.ready`);
    check(await client.evaluate('document.documentElement.scrollWidth===innerWidth'),'page overflow in '+path+' at '+width);
    await renderedTextContrast(client, `${path} at ${width} in ${mode}`);
    const shot=await client.cdp('Page.captureScreenshot',{format:'png'});
    const file=path.slice(1).replace('/','-')+'-'+width+'-'+mode+'.png';
    await writeFile(client.artifacts+'/'+file,Buffer.from(shot.data,'base64'));
    files.push(file);
   }
  }
  return files;
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});
  await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
}
