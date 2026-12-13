import assert from 'node:assert/strict';

const sets={nimbus:{mono:'Noto Mono'},liberation:{mono:'Liberation Mono'}};
export async function applyFontSet(client,name) {
 const fonts=sets[name];assert.ok(fonts,'unknown UI font set: '+name);
 await client.cdp('DOM.enable');await client.cdp('CSS.enable');
 const {frameTree}=await client.cdp('Page.getFrameTree');
 const {styleSheetId}=await client.cdp('CSS.createStyleSheet',{frameId:frameTree.frame.id,force:true});
 const mono=JSON.stringify(fonts.mono);
 await client.cdp('CSS.setStyleSheetText',{styleSheetId,text:`
  :root { --mono: ${mono}, monospace !important; }
  .blocked-reason { font-family: var(--mono) !important; }
 `});
 await client.evaluate('document.fonts.ready.then(()=>new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r))))');
}
export async function assertFontSet(client,name) {
 const expected=sets[name];assert.ok(expected,'unknown UI font set: '+name);
 const theme=await client.evaluate('document.documentElement.dataset.theme');
 const family=expected.mono;
 const {root}=await client.cdp('DOM.getDocument');
 const {nodeId}=await client.cdp('DOM.querySelector',{nodeId:root.nodeId,selector:'.server-facts .page-fact .fact-value'});
 const {fonts}=await client.cdp('CSS.getPlatformFontsForNode',{nodeId});
 assert.ok(fonts.some(font=>font.familyName===family&&font.glyphCount>0)&&fonts.every(font=>!font.glyphCount||font.familyName===family),'wrong rendered font '+JSON.stringify({name,theme,family,fonts}));
 return {theme,fonts};
}
export async function fontEvidence(client,name) {
 const result=[];
 for(const theme of ['dark','light']) {
  await client.evaluate(`theme(${JSON.stringify(theme)});document.fonts.ready`);
  result.push(await assertFontSet(client,name));
 }
 await client.evaluate('theme("dark")');
 return result;
}
