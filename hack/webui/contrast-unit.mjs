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
test('shared restyle palette matches the selected design',()=>{
 const expected={
  bg:['#eceef5','#151821'],panel:['#ffffff','#202430'],panel2:['#f7f8fb','#262b39'],
  fg:['#242738','#f0f2f8'],muted:['#535c73','#b4bdd2'],dim:['#3c475f','#a0abc6'],
  accent:['#6630c4','#c6a9ff'],passed:['#076c43','#7bddac'],failed:['#c01c3d','#ff929f'],
  running:['#855400','#f0ce7a'],assist:['#855400','#f0ce7a'],merged:['#006a96','#88cee8'],review:['#a42188','#e9a1db'],
  line:['#dce0ea','#3c4355'],'inner-line':['#edf0f5','#303647'],'window-edge':['#e2e5ed','#373e50'],
  strip:['#f7f8fb','#262b39'],'strip-line':['#e2e5ed','#373e50'],'strip-dim':['#535c73','#b4bdd2'],
  'row-hover':['#f0edfa','#2c3043'],selected:['#eae3f8','#38314d'],'selected-mark':['#6630c4','#c6a9ff'],
  'state-fill':['#f0f2f7','#303647'],'fill-passed':['#e7f4ed','#213a32'],'fill-failed':['#fcebef','#402b38'],
  'fill-running':['#faf1d9','#3b3528'],'fill-working':['#eee8fa','#362f4b'],'fill-merged':['#e7f1f8','#243845'],'fill-review':['#f6eafa','#3d2c43'],
  'header-bg':['#282a36','#191a21'],'header-line':['#191a21','#44475a'],'header-current':['#44475a','#3a3450'],
  'header-panel':['#343746','#282a36'],'header-panel2':['#383b4c','#282a36'],'header-muted':['#b9c0d8','#b0b8d1'],
  'header-shadow':['rgb(30 32 44 / .18)','rgb(0 0 0 / .30)'],
  'header-border':['#4d5066','#44475a'],'header-failed':['#ff8f8f','#ff5555'],scroll:['#8992a6','#707e9b'],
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
 assert.match(css,/\.bar:focus-visible, \.repos a.row:focus-visible \.bar \{ background: currentColor;/);
});
test('semantic badge rules share fills and borders across themes and run identity',()=>{
 const expected=[['.state:is(.passed, .closed, .online)','fill-passed'],['.state.failed','fill-failed'],['.state:is(.running, .held, .idle)','fill-running'],['.state.working','fill-working'],['.state:is(.merged, .released)','fill-merged'],['.state.review','fill-review'],['.state.blocked','fill-failed']];
 for(const [selector,fill] of expected)assert.ok(css.includes(selector+' { '+(selector==='.state.review'?'color: var(--review); ':selector==='.state.blocked'?'color: var(--failed); ':'')+'--state-fill: var(--'+fill+');'),selector);
 assert.match(css,/\.state \{[^}]*border: 1px solid var\(--badge-border\);[^}]*background: var\(--state-fill\);/);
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
 assert.equal(declaration('.issue-label','background'),'var(--issue-label-fill)');
 assert.equal(declaration('.issue-label','border'),'1px solid var(--issue-label-border)');
 assert.match(css,/\.milestones \.ms-row\[aria-current="true"\], \.repo-side :is\(\.repo-filter, \.repo-group\)\[aria-current="true"\] \{ background: linear-gradient\(var\(--accent\), var\(--accent\)\) left \/ 3px 100% no-repeat, color-mix\(in srgb, var\(--selected\) 50%, var\(--panel\)\); background-origin: border-box; border-bottom-color: transparent; color: var\(--fg\); font-weight: var\(--weight-heading\);/);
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


test('owner indicators keep 3:1 on row surfaces, including selected milestones',()=>{
 for(const palette of ['light','dark']){
  const selected=resolve('color-mix(in srgb, var(--selected) 50%, var(--panel))',palette);
  for(const name of ['passed','failed','running','accent','merged','review','dim']){
   for(const surface of [...surfaces.map(n=>colour(n,palette)),selected]){
    assert.ok(contrast(colour(name,palette),surface)>=3,palette+' indicator '+name);
   }
  }
 }
 const previous={passed:'#176044',failed:'#ad283e',running:'#775006',accent:'#6039b5',merged:'#1b5b79',review:'#8b347b'};
 const chroma=c=>Math.max(...c.slice(0,3))-Math.min(...c.slice(0,3));
 for(const [name,value] of Object.entries(previous))assert.ok(chroma(colour(name,'light'))>chroma(resolve(value,'light')),'more vivid light '+name);
});

test('milestone progress fills done and in progress in the runs colours, 3:1 against the track and separated from each other',()=>{
 // #2595: done is the runs' passed green, in progress the runs' running colour; the rest is the empty track.
 assert.equal(declaration('.segment-done','background'),'var(--passed)');
 assert.equal(declaration('.segment-progress','background'),'var(--running)');
 assert.equal(declaration('.passed','color'),'var(--passed)');
 assert.equal(declaration('.running','color'),'var(--running)');
 assert.doesNotMatch(css,/\.segment-(?:closed|merged|review|working|blocked|idle|backlog)\b|--backlog\b/,'retired per-status segments and their colour');
 const track=declaration('.done-bar','background'),gap=parseFloat(declaration('.done-bar','gap'));
 const order=['done','progress'];
 for(const palette of ['light','dark']){
  const ground=resolve(track,palette),fill=Object.fromEntries(order.map(kind=>[kind,resolve(declaration('.segment-'+kind,'background'),palette)]));
  for(const kind of order)assert.ok(contrast(fill[kind],ground)>=3,palette+' '+kind+' against the track '+contrast(fill[kind],ground).toFixed(2));
  for(let i=1;i<order.length;i++){
   // Neighbours reach 3:1 directly, or a gap of the track (itself 3:1 against
   // both sides, asserted above) separates them: the WCAG 1.4.11 boundary.
   const pair=contrast(fill[order[i-1]],fill[order[i]]);
   assert.ok(pair>=3||gap>=1,palette+' '+order[i-1]+'/'+order[i]+' '+pair.toFixed(2)+' needs 3:1 or a track gap');
  }
 }
});
