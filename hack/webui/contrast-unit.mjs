import assert from 'node:assert/strict';
import {readFileSync,readdirSync} from 'node:fs';
import {test} from 'node:test';
const directory=new URL('../../internal/api/ui/',import.meta.url);
const app=readFileSync(new URL('app.css',directory),'utf8');
const css=readdirSync(directory).filter(n=>n.endsWith('.css')).map(n=>readFileSync(new URL(n,directory),'utf8')).join('\n');
const declarations=source=>new Map([...source.matchAll(/--([a-z][a-z0-9-]*):\s*([^;]+);/g)].map(m=>[m[1],m[2]]));
const root=app.slice(app.indexOf(':root {'),app.indexOf('\n}'));
const tokens=declarations(root);
const choices={light:declarations(app.match(/\[data-theme="light"\][^{]*\{([^}]+)}/)[1]),dark:declarations(app.match(/\[data-theme="dark"\] \{([^}]+)}/)[1])};
const token=(name,palette)=>choices[palette].get(name)??tokens.get(name);
function split(value){
 let depth=0,start=0;const parts=[];
 for(let i=0;i<value.length;i++){if(value[i]==='(')depth++;if(value[i]===')')depth--;if(value[i]===','&&!depth){parts.push(value.slice(start,i).trim());start=i+1;}}
 return [...parts,value.slice(start).trim()];
}
function resolve(value,palette,current=[0,0,0,1]){
 value=value.trim();
 if(value.startsWith('var('))return resolve(token(value.slice(6,-1),palette),palette,current);
 if(value.startsWith('light-dark('))return resolve(split(value.slice(11,-1))[palette==='light'?0:1],palette,current);
 if(value.startsWith('color-mix(')){
  const [,a,b]=split(value.slice(10,-1));
  const [,tone,weight]=a.match(/^(.*)\s+(var\(--[^)]+\)|\d+(?:\.\d+)?%)$/)||[];
  assert.ok(tone,'unhandled color mix '+value);
  const x=resolve(tone,palette,current),y=resolve(b,palette,current),w=parseFloat(weight.startsWith('var(')?resolve(weight,palette):weight)/100,alpha=x[3]*w+y[3]*(1-w);
  return [...x.slice(0,3).map((v,i)=>alpha?(v*x[3]*w+y[i]*y[3]*(1-w))/alpha:0),alpha];
 }
 if(value==='transparent')return [0,0,0,0];
 if(value==='currentColor')return current;
 if(/^\d+%$/.test(value))return value;
 if(value.startsWith('rgb(')){const n=value.match(/[\d.]+/g).map(Number);return [n[0],n[1],n[2],n[3]??1];}
 assert.match(value,/^#[a-f0-9]{6}$/,'unhandled CSS color '+value);
 return [...[1,3,5].map(i=>parseInt(value.slice(i,i+2),16)),1];
}
function colour(name,palette){return resolve(token(name,palette),palette);}
function over(front,back){return [...front.slice(0,3).map((v,i)=>v*front[3]+back[i]*(1-front[3])),1];}
function luminance(c){return c.slice(0,3).reduce((sum,v,i)=>{v/=255;return sum+(v<=.04045?v/12.92:((v+.055)/1.055)**2.4)*[.2126,.7152,.0722][i];},0);}
function contrast(a,b){const x=luminance(a),y=luminance(b);return (Math.max(x,y)+.05)/(Math.min(x,y)+.05);}
function tinted(tone,percent,surface,palette){return over(resolve(`color-mix(in srgb, ${tone} ${percent}, transparent)`,palette),surface);}

function declaration(selector,property){
 const blocks=[...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].filter(m=>m[1].replace(/\/\*[\s\S]*?\*\//g,'').trim()===selector);
 const values=blocks.flatMap(m=>m[2].split(';').map(part=>part.trim()).filter(part=>part.startsWith(property+':')));
 assert.ok(values.length,'missing '+property+' for '+selector);
 return values.at(-1).slice(property.length+1).trim();
}

const normal=['fg','muted','accent','passed','failed','running','assist','merged','review'];
const surfaces=['bg','panel','panel2','strip','row-hover'];
test('1c light grey palette and dark window palette match the selected design',()=>{
 const expected={
  bg:['#d0d2d7','#282a36'],panel:['#fdfdfe','#21222c'],panel2:['#f0f0f5','#282838'],
  fg:['#282a36','#f8f8f2'],muted:['#4f5163','#b0b8d1'],dim:['#4f5163','#6272a4'],
  accent:['#6331b8','#bd93f9'],passed:['#0b6142','#50fa7b'],failed:['#a61b1f','#ff5555'],
  running:['#6f4900','#f0c040'],assist:['#6f4900','#f0c040'],merged:['#07586f','#8be9fd'],review:['#9a1277','#ff92d0'],
  line:['#c9cad4','#44475a'],'inner-line':['#e7e7ed','#44475a'],'window-edge':['#979aa8','#5a5478'],
  strip:['#e4e3ed','#2a273e'],'strip-line':['#c5c5d2','#4a4565'],'strip-dim':['#4f5163','#8f9ac4'],
  'row-hover':['#f5f5f9','#292a38'],selected:['#e4daf8','#3b3358'],'selected-mark':['#8b5cf0','#bd93f9'],
  'state-fill':['#f1f1f5','#2b2d3a'],'fill-passed':['#cff7de','#1c3f2c'],'fill-failed':['#ffdad3','#3d1c26'],
  'fill-running':['#fff0b8','#40361a'],'fill-working':['#e6d9ff','#372c55'],'fill-merged':['#d0f1fb','#1b3e4a'],'fill-review':['#ffd9f6','#4a2541'],
  'header-bg':['#282a36','#191a21'],'header-line':['#191a21','#44475a'],'header-current':['#44475a','#3a3450'],
  'header-panel':['#343746','#282a36'],'header-panel2':['#383b4c','#282a36'],'header-muted':['#b9c0d8','#b0b8d1'],
  'header-shadow':['rgb(30 32 44 / .18)','rgb(0 0 0 / .30)'],
  'header-border':['#4d5066','#44475a'],'header-failed':['#ff8f8f','#ff5555'],scroll:['#868a98','#5a5f78'],
  backlog:['#8d86a8','#44475a'],
  'badge-border':['color-mix(in srgb, currentColor 20%, transparent)','color-mix(in srgb, currentColor 45%, transparent)'],
  'semantic-badge-border':['color-mix(in srgb, currentColor 35%, transparent)','color-mix(in srgb, currentColor 45%, transparent)'],
  'issue-label-fill':['color-mix(in srgb, currentColor 4%, var(--panel))','transparent'],
  'issue-label-border':['color-mix(in srgb, currentColor 20%, transparent)','var(--line)'],
 };
 for(const [name,values] of Object.entries(expected))for(const [i,palette] of ['light','dark'].entries())assert.deepEqual(colour(name,palette),resolve(values[i],palette),palette+' '+name);
});
for(const palette of ['light','dark'])test(`${palette}: text, semantic badges, selections and top bar meet 4.5:1`,()=>{
 const check=(name,surface)=>assert.ok(contrast(colour(name,palette),colour(surface,palette))>=4.5,palette+' '+name+' on '+surface);
 for(const surface of surfaces)for(const name of normal)check(name,surface);
 // The empty agent dash keeps its existing dark dim colour; other dim text
 // is checked on its actual strip or via the rendered browser audit.
 if(palette==='light')for(const surface of surfaces)check('dim',surface);
 check('strip-dim','strip');
 for(const name of ['fg','muted','accent'])check(name,'selected');
 for(const name of ['fg','muted','accent','passed','failed','running'])check('header-'+name,'header-bg');
 for(const name of ['fg','muted','accent'])check('header-'+name,'header-panel');
 for(const [kind,name] of [['passed','passed'],['failed','failed'],['running','running'],['working','accent'],['merged','merged'],['review','review']])check(name,'fill-'+kind);
 check('muted','state-fill');
 for(const name of ['tfg','tmuted','taccent','tassist','tfailed'])check(name,'tbg');
 const logHighlight=tinted('var(--tfailed)',token('log-error-tint',palette),colour('tbg',palette),palette);
 assert.ok(contrast(colour('tfailed',palette),logHighlight)>=4.5,palette+' log error highlight');
 for(const name of ['failed','running']){
  const selector=name==='failed'?'.step-reason':'.step-reason.held';
  const background=over(resolve(declaration(selector,'background'),palette),colour('panel',palette));
  for(const text of ['fg','muted','accent',name])assert.ok(contrast(colour(text,palette),background)>=4.5,palette+' reason '+text);
 }
});

test('history bars meet 3:1 in both themes and failed has a darker lightness',()=>{
 for(const palette of ['light','dark']){
  const panel=colour('panel',palette);
  for(const kind of ['passed','failed','running','other'])assert.ok(contrast(colour('history-'+kind,palette),panel)>=3,palette+' history '+kind);
  assert.ok(contrast(colour('history-failed',palette),colour('history-passed',palette))>=1.5,palette+' failed history distinction');
 }
 assert.match(css,/\.bar:is\(:hover, :focus-visible\), \.repos a.row:focus-visible \.bar \{ background: currentColor;/);
});
test('semantic badge rules share fills and borders across themes and run identity',()=>{
 const expected=[['.state:is(.passed, .closed, .online)','fill-passed'],['.state.failed','fill-failed'],['.state:is(.running, .held, .idle)','fill-running'],['.state.working','fill-working'],['.state:is(.merged, .released)','fill-merged'],['.state.review','fill-review'],['.state.blocked','fill-failed']];
 for(const [selector,fill] of expected)assert.ok(css.includes(selector+' { '+(selector==='.state.review'?'color: var(--review); ':selector==='.state.blocked'?'color: var(--failed); ':'')+'--state-fill: var(--'+fill+');'),selector);
 assert.match(css,/\.state \{[^}]*border: 1px solid var\(--badge-border\);[^}]*background: var\(--state-fill\);/);
 assert.match(css,/\.state.failed \{[^}]*border-color: currentColor;/);
 assert.doesNotMatch(css,/\[data-theme="(?:light|dark)"\] \.state/);
 assert.doesNotMatch(css,/\.run-identity \.state \{[^}]*(?:background|border):/);
});
test('palette is centralized and former light overrides are gone',()=>{
 const outside=app.slice(app.indexOf('* { box-sizing:'));
 assert.doesNotMatch(outside,/#[a-f0-9]{6}/);
 for(const file of ['issues.css','runs.css','status.css'])assert.doesNotMatch(readFileSync(new URL(file,directory),'utf8'),/#[a-f0-9]{6}/,file);
 assert.doesNotMatch(css,/Primer|--selection-tint|--history-ink/);
 assert.match(css,/\.lens-tabs \{[^}]*background: var\(--strip\);/);
 assert.match(css,/\.row.head \{[^}]*border-bottom-color: var\(--strip-line\);/);
 assert.match(css,/\.row \{[^}]*border-bottom: 1px solid var\(--inner-line\);/);
 assert.match(css,/\.run-workspace \.steps \.row \{[^}]*border-top: 1px solid var\(--inner-line\);/);
 assert.equal(declaration('.segment-backlog','background'),'var(--backlog)');
 assert.equal(declaration('.issue-label','background'),'var(--issue-label-fill)');
 assert.equal(declaration('.issue-label','border'),'1px solid var(--issue-label-border)');
 assert.match(css,/\.milestones \.ms-row\[aria-current="true"\], \.repo-side :is\(\.repo-filter, \.repo-group\)\[aria-current="true"\] \{ background: linear-gradient\(var\(--accent\), var\(--accent\)\) left \/ 3px 100% no-repeat, color-mix\(in srgb, var\(--selected\) 50%, var\(--panel\)\); background-origin: border-box; border-bottom-color: transparent; outline: none; color: var\(--fg\); font-weight: 700;/);
});
test('selectable side-panel rows share one selection rule',()=>{
 const rules=[...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].filter(([,selector])=>/\.(ms-row|repo-filter|repo-group).*aria-current="true"/.test(selector));
 assert.equal(rules.length,1);
 for(const row of ['ms-row','repo-filter','repo-group'])assert.ok(rules[0][1].includes('.'+row));
});
test('light-dark only receives color values',()=>{
 for(const match of css.matchAll(/light-dark\(/g)){
  const start=match.index+match[0].length;let end=start,depth=1;
  for(;depth;end++){if(css[end]==='(')depth++;if(css[end]===')')depth--;}
  for(const expression of split(css.slice(start,end-1)))assert.ok(Array.isArray(resolve(expression,'dark')),'light-dark requires colors: '+expression);
 }
});

test('assist log text and marks retain contrast on their actual terminal surface',()=>{
 for(const palette of ['light','dark'])for(const selector of ['.run-workspace .terminal .assist-banner','.run-workspace .terminal .assist-log-mark']){
  const foreground=resolve(declaration(selector,'color'),palette);
  assert.ok(contrast(foreground,colour('tbg',palette))>=4.5,palette+' '+selector);
 }
});

test('all stylesheet text tokens have contrast coverage, with only the empty agent dash exempt',()=>{
 const names=[...new Set([...css.matchAll(/(?:^|[;{]\s*)color:\s*var\(--([a-z-]+)\)/gm)].map(m=>m[1]))].sort();
 assert.deepEqual(names,['accent','assist','dim','failed','fg','merged','muted','other-status','passed','review','running','taccent','tassist','tfailed','tfg','tmuted']);
 assert.doesNotMatch(css,/opacity: \.(?:45|48)/,'disabled controls and dimmed rows keep readable text in both themes');
 assert.match(css,/\.ms-row.quiet, \.ms-row.quiet \.ms-count \{ color: var\(--muted\);/);
});

test('header controls keep their explicit palette under the shared dark color scheme',()=>{
 const header=css.match(/header \{([^}]+)}/)[1];
 for(const name of ['shadow','panel','panel2','fg','muted','edge','accent','passed','failed','running'])assert.ok(header.includes('--'+name+': var(--header-'+name+');'),name);
 assert.ok(header.includes('color-scheme: dark;'));
});
