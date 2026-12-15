import {check} from './cdp.mjs';

export function inlineFontDraw(rows,read) {
 const changed=[];
 for(const row of rows)for(const node of row.querySelectorAll('*')) {
  const style=getComputedStyle(node),parent=getComputedStyle(node.parentElement);
  if(style.display.startsWith('inline')&&node.checkVisibility()&&(style.fontFamily!==parent.fontFamily||style.fontSize!==parent.fontSize))changed.push([node,node.style.fontSize,parseFloat(style.fontSize)]);
 }
 const normal=read();
 try {
  for(const [node,,size] of changed)node.style.fontSize=size*1.5+'px';
  return {normal,enlarged:read()};
 } finally {for(const [node,size] of changed)node.style.fontSize=size;}
}

// Generic page checks that any screen can run after it paints: a JavaScript
// value printed as text ("null", "undefined", "NaN", "[object Object]").
// Log output is data, not page text, so preformatted blocks are skipped.
export async function strayText(client,context) {
 const stray=await client.evaluate(`(()=>{
  const found=[],word=/^(null|undefined|NaN|\\[object Object\\])$/,inside=/\\b(undefined|NaN)\\b|\\[object Object\\]/;
  const walker=document.createTreeWalker(document.querySelector('main'),NodeFilter.SHOW_TEXT);
  for(let node=walker.nextNode();node;node=walker.nextNode()){
   const text=node.textContent.trim();
   if(!text||node.parentElement.closest('pre,code,textarea,.terminal'))continue;
   if(word.test(text)||inside.test(text))found.push({text,parent:node.parentElement.className||node.parentElement.tagName});
  }
  for(const node of document.querySelectorAll('main [title],main [aria-label]'))for(const name of ['title','aria-label']){
   const text=node.getAttribute(name);if(text&&(word.test(text.trim())||inside.test(text)))found.push({attribute:name,text,parent:node.className||node.tagName});
  }
  return found;
 })()`);
 check(stray.length===0,'stray value text on the page '+JSON.stringify({context,stray}));
}

// Cells of one row must not draw over each other or out of their own grid
// cell toward a neighbour. A cell's ink is its own box plus every visible descendant box and text
// run, clipped where an element inside the cell hides its overflow (an
// ellipsis is neither an overlap nor a spill).
export async function cellOverlap(client,context,selector='main .row,main .setting-row') {
 const overlaps=await client.evaluate(`(()=>{
  const clipped=(rect,from,cell)=>{
   const box={left:rect.left,right:rect.right,top:rect.top,bottom:rect.bottom};
   for(let node=from;node&&cell.contains(node);node=node.parentElement){
    const style=getComputedStyle(node),edge=node.getBoundingClientRect();
    if(style.overflowX!=='visible'){box.left=Math.max(box.left,edge.left);box.right=Math.min(box.right,edge.right);}
    if(style.overflowY!=='visible'){box.top=Math.max(box.top,edge.top);box.bottom=Math.min(box.bottom,edge.bottom);}
   }
   return box;
  };
  const ink=cell=>{
   const parts=[cell.getBoundingClientRect()].map(rect=>({left:rect.left,right:rect.right,top:rect.top,bottom:rect.bottom}));
   for(const node of cell.querySelectorAll('*'))if(node.checkVisibility())parts.push(clipped(node.getBoundingClientRect(),node.parentElement,cell));
   const walker=document.createTreeWalker(cell,NodeFilter.SHOW_TEXT),range=document.createRange();
   for(let text=walker.nextNode();text;text=walker.nextNode()){
    if(!text.textContent.trim()||!text.parentElement.checkVisibility())continue;
    range.selectNodeContents(text);
    for(const rect of range.getClientRects())if(rect.width&&rect.height)parts.push(clipped(rect,text.parentElement,cell));
   }
   const real=parts.filter(box=>box.right-box.left>0&&box.bottom-box.top>0);
   return {left:Math.min(...real.map(box=>box.left)),right:Math.max(...real.map(box=>box.right)),top:Math.min(...real.map(box=>box.top)),bottom:Math.max(...real.map(box=>box.bottom))};
  };
  const found=[];
  for(const row of document.querySelectorAll(${JSON.stringify(selector)})){
   if(!row.checkVisibility())continue;
   const cells=[...row.children].filter(cell=>cell.checkVisibility()&&cell.getBoundingClientRect().width).map(cell=>({cell,ink:ink(cell),box:cell.getBoundingClientRect()}));
   // A spill counts toward a neighbour: left of a cell that has one on its left, right of one with a cell on its right.
   for(const [index,{cell,ink,box}] of cells.entries()){
    const out=Math.max(index>0?box.left-ink.left:0,index<cells.length-1?ink.right-box.right:0);
    if(out>1)found.push({row:row.className,spills:cell.textContent.slice(0,40),cell:cell.className,by:Math.round(out)});
   }
   for(let i=0;i<cells.length;i++)for(let j=i+1;j<cells.length;j++){
    const a=cells[i].ink,b=cells[j].ink;
    const x=Math.min(a.right,b.right)-Math.max(a.left,b.left),y=Math.min(a.bottom,b.bottom)-Math.max(a.top,b.top);
    if(x>.5&&y>.5)found.push({row:row.className,first:cells[i].cell.textContent.slice(0,40),second:cells[j].cell.textContent.slice(0,40),by:Math.round(x)});
   }
  }
  return found;
 })()`);
 check(overlaps.length===0,'row cells overlap or spill '+JSON.stringify({context,overlaps}));
}

// A list with a visible header row is one table: the header and every row show
// the same number of cells, and each column starts at the same x on all rows.
export async function columnAlignment(client,context) {
 const ragged=await client.evaluate(`(()=>{
  const found=[];
  for(const head of document.querySelectorAll('main .row.head')){
   if(!head.checkVisibility())continue;
   const list=head.parentElement,starts=row=>[...row.children].filter(cell=>cell.checkVisibility()&&cell.getBoundingClientRect().width).map(cell=>Math.round(cell.getBoundingClientRect().left));
   const expected=starts(head);
   for(const row of list.querySelectorAll(':scope > a.row,:scope > .row:not(.head):not(.ms-title)')){
    if(!row.checkVisibility())continue;
    const actual=starts(row);
    if(actual.length!==expected.length||actual.some((left,i)=>Math.abs(left-expected[i])>1))found.push({list:list.className,header:expected,row:actual,text:row.textContent.slice(0,40)});
   }
  }
  return found;
 })()`);
 check(ragged.length===0,'header and row columns do not line up '+JSON.stringify({context,ragged}));
}


// Draw text with wider font metrics and require the list to fit without hiding a reason.
export async function widerDraw(client,context,selector='main') {
 const wide=await client.evaluate(`(()=>{
  const list=document.querySelector(${JSON.stringify(selector)}),spacing=list.style.letterSpacing;
  list.style.letterSpacing='.12em';fitRunMessages(main);fitRepoHistory(main);
  try {
   const reasons=[...list.querySelectorAll('.key-reason,.repo-why,.message-reason')].filter(node=>node.checkVisibility()&&node.textContent.trim()).map(node=>({text:node.textContent,cut:node.scrollWidth>node.clientWidth+1||getComputedStyle(node).textOverflow==='ellipsis',disclosed:node.matches('.repo-why')&&node.clientWidth>0&&getComputedStyle(node).textOverflow==='ellipsis'&&node.title.startsWith(node.textContent)}));
   // The disclosed fix-resume statistics intentionally use a labelled scrolling region.
   const scrolling=[...list.querySelectorAll('*')].filter(node=>!node.closest('.stats-details')&&['auto','scroll'].includes(getComputedStyle(node).overflowX)&&node.scrollWidth>node.clientWidth+1).map(node=>node.getAttribute('aria-label')||node.className);
   return {scroll:list.scrollWidth,client:list.clientWidth,tracks:getComputedStyle(list).gridTemplateColumns,reasons,scrolling,page:document.documentElement.scrollWidth>innerWidth};
  } finally {list.style.letterSpacing=spacing;fitRunMessages(main);fitRepoHistory(main);}
 })()`);
 check(wide.scroll<=wide.client&&!wide.scrolling.length&&!wide.page&&wide.reasons.every(reason=>!reason.cut||reason.disclosed),'list scrolls sideways or cuts a reason with wider font metrics '+JSON.stringify({context,...wide}));
 return wide;
}
