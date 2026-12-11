// Self-contained so the browser check can evaluate this same function in the page.
export function headerLabel(node,header,clientWidth) {
 const box=node.getBoundingClientRect(),edge=header.getBoundingClientRect(),chars=[];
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
 const whole=!clipped&&chars.filter(c=>/\S/.test(c.char)&&c.rect).every(({rect:r})=>r.left>=box.left-.5&&r.right<=box.right+.5&&r.top>=edge.top-.5&&r.bottom<=edge.bottom+.5&&r.left>=0&&r.right<=clientWidth+.5);
 return {text:chars.map(c=>c.char).join(''),whole,clipped,breaks};
}

// Inputs paint placeholders outside the text-node tree.
export function jumpPlaceholder(input,hint) {
 const style=getComputedStyle(input),probe=document.createElement('span');
 Object.assign(probe.style,{position:'fixed',visibility:'hidden',whiteSpace:'pre',font:getComputedStyle(input,'::placeholder').font,letterSpacing:style.letterSpacing});
 document.body.append(probe);
 const content=input.clientWidth-parseFloat(style.paddingLeft)-parseFloat(style.paddingRight);
 const measure=text=>{probe.textContent=text;return probe.getBoundingClientRect().width;};
 try {
  return {text:input.placeholder,content,width:measure(input.placeholder),fullWidth:measure(hint),shortWidth:measure('Jump'),aria:input.getAttribute('aria-label')};
 } finally {probe.remove();}
}
