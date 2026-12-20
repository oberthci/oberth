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
 if(/^#[a-f0-9]{3}$/.test(value)) value='#'+[...value.slice(1)].map(c=>c+c).join('');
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

const normal=['fg','fg2','muted','dim','accent','passed','failed','running','assist','merged'];
const surfaces=['bg','panel','panel2','strip','row-hover'];
const headerInk=['fg','muted','accent','passed','failed','running'].map(name=>'header-'+name);
const terminalInk=['tfg','tmuted','taccent','tassist','tfailed'];
test('shared restyle palette matches the selected design',()=>{
 const expected={
  bg:['#eceef5','#151821'],panel:['#ffffff','#202430'],panel2:['#f7f8fb','#262b39'],
  fg:['#1f2233','#f0f2f8'],muted:['#475066','#b4bdd2'],dim:['#3c475f','#a0abc6'],
  accent:['#6630c4','#c6a9ff'],passed:['#076c43','#7bddac'],failed:['#c01c3d','#ff929f'],
  running:['#7a4d00','#f0ce7a'],assist:['#7a4d00','#f0ce7a'],merged:['#006a96','#88cee8'],
  line:['#dce0ea','#3c4355'],'inner-line':['#edf0f5','#303647'],'window-edge':['#e2e5ed','#373e50'],
  strip:['#f7f8fb','#262b39'],'strip-line':['#e2e5ed','#373e50'],'strip-dim':['#475066','#b4bdd2'],
  'row-hover':['#f0edfa','#2c3043'],selected:['#eae3f8','#3d3456'],'selected-mark':['#6630c4','#c6a9ff'],
  'state-fill':['#f0f2f7','#303647'],'fill-passed':['#e7f4ed','#213a32'],'fill-failed':['#fcebef','#402b38'],
  'fill-running':['#faf1d9','#3b3528'],'fill-in-progress':['#eee8fa','#362f4b'],'fill-merged':['#e7f1f8','#243845'],
  'header-bg':['#282a36','#191a21'],'header-line':['#191a21','#44475a'],'header-current':['#44475a','#3a3450'],
  'header-panel':['#343746','#282a36'],'header-panel2':['#383b4c','#282a36'],'header-muted':['#c3c9de','#c3c9de'],
  'header-shadow':['rgb(0 0 0 / .18)','rgb(0 0 0 / .18)'],
  'header-border':['#5a5e78','#555970'],'header-failed':['#ff8f8f','#ff5555'],scroll:['#8992a6','#707e9b'],
  'badge-border':['color-mix(in srgb, currentColor 12%, transparent)','color-mix(in srgb, currentColor 24%, transparent)'],
  'semantic-badge-border':['color-mix(in srgb, currentColor 18%, transparent)','color-mix(in srgb, currentColor 26%, transparent)'],
  'issue-label-fill':['color-mix(in srgb, currentColor 5%, var(--panel))','color-mix(in srgb, currentColor 8%, var(--panel))'],
  'issue-label-border':['color-mix(in srgb, currentColor 20%, transparent)','var(--line)'],
 };
 for(const [name,values] of Object.entries(expected))for(const [i,palette] of ['light','dark'].entries())assert.deepEqual(colour(name,palette),resolve(values[i],palette),palette+' '+name);
});
for(const palette of ['light','dark'])test(`${palette}: text, semantic badges, selections and top bar meet 4.5:1`,()=>{
 const check=(name,surface)=>assert.ok(contrast(colour(name,palette),colour(surface,palette))>=4.5,palette+' '+name+' on '+surface);
 for(const surface of surfaces)for(const name of normal)check(name,surface);
 check('strip-dim','strip');
 for(const name of ['fg','fg2','muted','accent'])check(name,'selected');
 for(const name of headerInk)check(name,'header-bg');
 for(const name of headerInk.slice(0,3))check(name,'header-panel');
 for(const [kind,name] of [['passed','passed'],['failed','failed'],['running','running'],['in-progress','accent'],['merged','merged']])check(name,'fill-'+kind);
 check('muted','state-fill');
 for(const name of terminalInk)check(name,'tbg');
 check('field-fg','field-bg');
 const logHighlight=tinted('var(--tfailed)',token('log-error-tint',palette),colour('tbg',palette),palette);
 assert.ok(contrast(colour('tfailed',palette),logHighlight)>=4.5,palette+' log error highlight');
 for(const name of ['failed','running']){
  const selector=name==='failed'?'.step-reason':'.step-reason.held';
  const background=over(resolve(declaration(selector,'background'),palette),colour('panel',palette));
  for(const text of ['fg','muted','accent',name])assert.ok(contrast(colour(text,palette),background)>=4.5,palette+' reason '+text);
 }
});

test('every stylesheet text colour has a contrast check',()=>{
 const checked=new Set([...normal,...headerInk,...terminalInk,'field-fg'].map(name=>`var(--${name})`));
 const foregrounds=[...css.replace(/\.tree\s*\{\s*color:\s*var\(--edge\);\s*\}/g,'').matchAll(/(?:^|[;{])\s*color:\s*([^;}]+)/gm)]
  .map(([,value])=>value.trim());
 // The milestone tree fork is aria-hidden decoration. Inherited text uses its parent's checked colour.
 const unchecked=[...new Set(foregrounds.filter(value=>value!=='inherit' && !checked.has(value)))];
 assert.deepEqual(unchecked,[],'stylesheet foregrounds without contrast checks');
});

test('history bars meet 3:1 in both themes and failed has a darker lightness',()=>{
 for(const palette of ['light','dark']){
  const panel=colour('panel',palette);
  for(const kind of ['passed','failed','running','other'])assert.ok(contrast(colour('history-'+kind,palette),panel)>=3,palette+' history '+kind);
  assert.notDeepEqual(colour('history-failed',palette),colour('history-passed',palette));
 }
 assert.match(css,/\.hist-fail \{ background: var\(--history-failed\)/);
});
test('semantic badge rules share fills and borders across themes and run identity',()=>{
 const expected=[['.state:is(.passed, .closed, .online)','fill-passed'],['.state.failed','fill-failed'],['.state:is(.running, .held, .idle)','fill-running'],['.state.in-progress','fill-in-progress'],['.state:is(.merged, .released)','fill-merged']];
 for(const [selector,fill] of expected)assert.ok(css.includes(selector+' { '+'--state-fill: var(--'+fill+');'),selector);
 assert.match(css,/\.state \{[^}]*border: 1px solid var\(--badge-border\);[^}]*background: var\(--state-fill\);/);
 assert.doesNotMatch(css,/\[data-theme="(?:light|dark)"\] \.state/);
 assert.doesNotMatch(css,/\.run-identity \.state \{[^}]*(?:background|border):/);
});
test('palette is centralized and former light overrides are gone',()=>{
 const outside=app.slice(app.indexOf('* { box-sizing:'));
 assert.doesNotMatch(outside,/#[a-f0-9]{6}/);
 for(const file of ['issues.css','runs.css','status.css'])assert.doesNotMatch(readFileSync(new URL(file,directory),'utf8'),/#[a-f0-9]{6}/,file);
 assert.match(css,/\.row \{[^}]*border-bottom: 1px solid var\(--inner-line\);/);
 assert.equal(declaration('.issue-label','background'),'var(--issue-label-fill)');
});
test('disabled text, tab strip and step dividers keep their colours',()=>{
 for(const [rule] of css.matchAll(/[^{}]*disabled[^{}]*\{[^}]*\}/g))assert.doesNotMatch(rule,/opacity:\s*0?\./,rule);
 assert.equal(declaration('.lens-tabs','background'),'var(--strip)');
 assert.equal(declaration('.run-workspace .steps .row','border-top'),'1px solid var(--inner-line)');
});
test('selectable side-panel rows share one selection rule',()=>{
 assert.equal(declaration('.msr.on','background'),'var(--selected)');
 assert.match(declaration('.msr.on','box-shadow'),/inset 3px 0 var\(--accent\)/);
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

test('list controls and selected rows retain readable text',()=>{
 for(const mode of ['light','dark']){
  for(const [text,surface] of [['field-fg','field-bg'],['fg','selected'],['accent','selected'],['fg2','panel']]){
   assert.ok(contrast(colour(text,mode),colour(surface,mode))>=4.5,mode+' '+text);
  }
 }
});

test('header controls keep their explicit palette under the shared dark color scheme',()=>{
 assert.equal(declaration('.hd','color-scheme'),'dark');
 assert.equal(declaration('.hbtn','background'),'var(--header-panel)');
 assert.equal(declaration('.hbtn','color'),'var(--header-fg)');
});


test('priority and continuation marks retain their distinct shape and colour',()=>{
 for(const mode of ['light','dark'])for(const tokenName of ['failed','muted','edge']){
  assert.ok(contrast(colour(tokenName,mode),colour('panel',mode))>=3,mode+' '+tokenName);
 }
 assert.match(declaration('.pri .high','clip-path'),/^polygon/);
 assert.match(declaration('.pri .low','clip-path'),/^polygon/);
});

test('milestone and lease progress use their prototype colours',()=>{
 assert.equal(declaration(':is(.lbar,.pbar) span','background'),'var(--passed)');
 assert.equal(declaration('.lbar span','background'),'var(--accent)');
});
