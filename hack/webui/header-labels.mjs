
// Self-contained so the browser check can evaluate this same function in the page.
export function headerLabel(node,header,clientWidth) {
 const box=node.getBoundingClientRect(),edge=header.getBoundingClientRect(),chars=[];
 if(node.tagName==='INPUT'){
  const style=getComputedStyle(node),placeholder=getComputedStyle(node,'::placeholder'),canvas=document.createElement('canvas'),context=canvas.getContext('2d');
  context.font=[placeholder.fontStyle,placeholder.fontWeight,placeholder.fontSize,placeholder.fontFamily].join(' ');
  const text=placeholder.textTransform==='uppercase'?node.placeholder.toUpperCase():placeholder.textTransform==='lowercase'?node.placeholder.toLowerCase():node.placeholder;
  const width=context.measureText(text).width+text.length*(parseFloat(placeholder.letterSpacing)||0);
  const available=box.width-parseFloat(style.borderLeftWidth)-parseFloat(style.borderRightWidth)-parseFloat(style.paddingLeft)-parseFloat(style.paddingRight);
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
