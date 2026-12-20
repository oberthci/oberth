import {writeFile} from 'node:fs/promises';
import {check,step} from './cdp.mjs';
import {inlineFontDraw} from './layout-checks.mjs';

// Include every breakpoint used by the existing row/capture suites, both sides
// of the workspace breakpoints, and desktop/phone delivery sizes.
const widths=[320,339,340,359,360,383,384,400,410,411,430,499,500,519,520,599,600,619,620,679,680,759,760,768,780,798,800,819,820,839,840,860,899,900,919,920,960,1024,1099,1100,1101,1199,1200,1201,1279,1280,1339,1340,1440,1579,1580,1600,1920];
export async function noRowScrollbars(client,context) {
 const cells=await client.evaluate(`[...document.querySelectorAll('main .row *,main .setting-row *,main .ms-row *')].filter(cell=>cell.checkVisibility()).map(cell=>{
  const style=getComputedStyle(cell);
  return {text:cell.textContent,overflowX:style.overflowX,overflowY:style.overflowY};
 }).filter(cell=>[cell.overflowX,cell.overflowY].some(value=>value==='auto'||value==='scroll'))`);
 check(cells.length===0,'scrollable cell in one-line row '+JSON.stringify({context,cells}));
}
// Font metrics differ between browser builds: one drew a monospace duration on a system-font line 1px
// taller and the row grew to 38px. Draw every inline run of another font or size 1.5 times larger; no
// one-line row may grow, so its height never depends on how a browser draws its fonts.
export async function tallerDraw(client,context,selector='main .row,main .setting-row') {
 const grown=await client.evaluate(`(()=>{
  const rows=[...document.querySelectorAll(${JSON.stringify(selector)})].filter(row=>row.checkVisibility()&&!row.matches('.issue-detail-workspace .page-fact'));
  const {normal:before,enlarged:after}=(${inlineFontDraw.toString()})(rows,()=>rows.map(row=>row.getBoundingClientRect().height));
  return rows.map((row,index)=>({row:row.className,text:row.textContent.slice(0,80),before:before[index],after:after[index]})).filter(row=>row.after>row.before+.5);
 })()`);
 check(!grown.length,'row height depends on font metrics '+JSON.stringify({context,grown}));
}
export function assertWorkspaceReads(client) {
  check(!client.requests.some(request=>request.path==='/mcp'&&/issue_(create|update|close|lock)/.test(request.body||'')),'workspace made a mutation');
}
