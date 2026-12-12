import {ok as check} from 'node:assert/strict';

// Self-contained so the browser check can evaluate this same function in the page.
export function headerLabel(node,header,clientWidth) {
 const box=node.getBoundingClientRect(),edge=header.getBoundingClientRect(),chars=[];
 if(node.tagName==='INPUT'){
  const style=getComputedStyle(node),placeholder=getComputedStyle(node,'::placeholder'),canvas=document.createElement('canvas'),context=canvas.getContext('2d');
  context.font=[placeholder.fontStyle,placeholder.fontWeight,placeholder.fontSize,placeholder.fontFamily].join(' ');
  const text=placeholder.textTransform==='uppercase'?node.placeholder.toUpperCase():placeholder.textTransform==='lowercase'?node.placeholder.toLowerCase():node.placeholder;
  const width=context.measureText(text).width+text.length*(parseFloat(placeholder.letterSpacing)||0);
  const available=node.clientWidth-parseFloat(style.paddingLeft)-parseFloat(style.paddingRight);
  const clipped=!!text&&width>available+.5;
  return {text,placeholder:true,textWidth:width,available,clipped,breaks:[],whole:!clipped&&box.left>=0&&box.right<=clientWidth+.5&&box.top>=edge.top-.5&&box.bottom<=edge.bottom+.5};
 }
 const walker=document.createTreeWalker(node,NodeFilter.SHOW_TEXT);
 let text;
 while((text=walker.nextNode())) {
  if(!text.parentElement.checkVisibility())continue;
  for(let index=0;index<text.data.length;index++) {
   const range=document.createRange();range.setStart(text,index);range.setEnd(text,index+1);
   const rect=[...range.getClientRects()].find(r=>r.width&&r.height);
   // Keep collapsed spaces: they still separate words even without a painted rect.
   chars.push({char:text.data[index],rect});
  }
 }
 const breaks=[];
 for(let index=1;index<chars.length;index++) {
  const before=chars[index-1],after=chars[index];
  if(/\S/.test(before.char)&&/\S/.test(after.char)&&before.rect&&after.rect&&Math.round(before.rect.top)!==Math.round(after.rect.top))breaks.push(index);
 }
 const clipped=node.scrollWidth>node.clientWidth+.5;
 const ink=chars.filter(c=>/\S/.test(c.char)&&c.rect),oneLine=ink.every(c=>Math.abs(c.rect.top-ink[0].rect.top)<1);
 const whole=!clipped&&(node.id!=='upstream-toggle'||oneLine)&&ink.every(({rect:r})=>r.left>=box.left-.5&&r.right<=box.right+.5&&r.top>=edge.top-.5&&r.bottom<=edge.bottom+.5&&r.left>=0&&r.right<=clientWidth+.5);
 return {text:chars.map(c=>c.char).join(''),whole,clipped,breaks,oneLine};
}

// Inputs paint placeholders outside the text-node tree.
export function jumpPlaceholder(input,hint,middle) {
 const style=getComputedStyle(input),probe=document.createElement('span');
 Object.assign(probe.style,{position:'fixed',visibility:'hidden',whiteSpace:'pre',fontFamily:style.fontFamily,fontSize:style.fontSize,fontStyle:style.fontStyle,fontWeight:style.fontWeight,fontStretch:style.fontStretch,letterSpacing:style.letterSpacing});
 document.body.append(probe);
 const content=input.getBoundingClientRect().width-parseFloat(style.borderLeftWidth)-parseFloat(style.borderRightWidth)-parseFloat(style.paddingLeft)-parseFloat(style.paddingRight);
 const measure=text=>{probe.textContent=text;return probe.getBoundingClientRect().width;};
 try {
  return {text:input.placeholder,content,width:measure(input.placeholder),fullWidth:measure(hint),middleWidth:measure(middle),shortWidth:measure('Jump'),aria:input.getAttribute('aria-label')};
 } finally {probe.remove();}
}

// Chromium's search input can reserve space inside the CSS content box. Inspect
// the actual placeholder in its user-agent shadow root rather than assuming fit.
export async function renderedJumpPlaceholder(client,hint,middle) {
 const measured=await client.evaluate(`(${jumpPlaceholder.toString()})(document.querySelector('#header-jump input'),${JSON.stringify(hint)},${JSON.stringify(middle)})`);
 const {root}=await client.cdp('DOM.getDocument',{depth:-1,pierce:true});
 const walk=(node,visit)=>{visit(node);for(const child of [...(node.children||[]),...(node.shadowRoots||[])])walk(child,visit);};
 let input,placeholder;
 walk(root,node=>{const attrs=node.attributes||[];if(node.nodeName==='INPUT'&&attrs[attrs.indexOf('aria-controls')+1]==='jump-list')input=node;});
 check(input,'jump input missing from Chromium DOM');
 walk(input,node=>{const attrs=node.attributes||[];if(attrs[attrs.indexOf('id')+1]==='placeholder')placeholder=node;});
 check(placeholder,'jump placeholder missing from Chromium shadow DOM');
 let renderedWidth=null;
 if(measured.text) {
  const {model}=await client.cdp('DOM.getBoxModel',{nodeId:placeholder.nodeId});
  renderedWidth=model.content[2]-model.content[0];
 }
 return {...measured,renderedWidth};
}

export async function assertJumpListSizing(client) {
 const viewportSized=await client.evaluate(`(()=>{
  const scan=rules=>[...rules].some(rule=>(rule.selectorText?.includes('.jump-list')&&rule.cssText.includes('100vw'))||(rule.cssRules&&scan(rule.cssRules))||(rule.styleSheet&&scan(rule.styleSheet.cssRules)));
  return [...document.styleSheets].some(sheet=>scan(sheet.cssRules));
 })()`);
 check(!viewportSized,'jump list must not retain viewport-width sizing');
}
