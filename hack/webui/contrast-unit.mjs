import assert from 'node:assert/strict';
import {readFileSync,readdirSync} from 'node:fs';
import {test} from 'node:test';

const directory=new URL('../../internal/api/ui/',import.meta.url);
const sheets=readdirSync(directory).filter(name=>name.endsWith('.css')).map(name=>readFileSync(new URL(name,directory),'utf8'));
const css=sheets.join('\n');
const themeBlock=/\[data-theme="(light|dark)"\] \{([^}]*)\}/g;
const declarations=source=>new Map([...source.matchAll(/--([a-z][a-z0-9-]*):\s*([^;]+);/g)].map(m=>[m[1],m[2]]));
const overrides=new Map([...css.matchAll(themeBlock)].map(m=>[m[1],declarations(m[2])]));
const tokens=declarations(css.replace(themeBlock,''));
const token=(name,palette)=>overrides.get(palette)?.get(name)??tokens.get(name);
const textTokens=[...new Set([...css.matchAll(/(?:^|[;{]\s*)color:\s*var\(--([a-z-]+)\)/gm)].map(m=>m[1]))].sort();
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
 assert.match(value,/^#[a-f0-9]{6}$/,'unhandled CSS color '+value);
 return [...[1,3,5].map(i=>parseInt(value.slice(i,i+2),16)),1];
}
function colour(name,palette){return resolve(token(name,palette),palette);}
function over(front,back){return [...front.slice(0,3).map((v,i)=>v*front[3]+back[i]*(1-front[3])),1];}
function luminance(c){return c.slice(0,3).reduce((sum,v,i)=>{v/=255;return sum+(v<=.04045?v/12.92:((v+.055)/1.055)**2.4)*[.2126,.7152,.0722][i];},0);}
function contrast(a,b){const x=luminance(a),y=luminance(b);return (Math.max(x,y)+.05)/(Math.min(x,y)+.05);}
function tinted(tone,percent,surface,palette){return over(resolve(`color-mix(in srgb, ${tone} ${percent}, transparent)`,palette),surface);}

test('every stylesheet text/status token is covered by the contrast matrix',()=>{
 assert.deepEqual(textTokens,['accent','assist','dim','failed','fg','merged','muted','other-status','passed','running','taccent','tassist','tfailed','tfg','tmuted']);
});
test('light tokens match the published Primer 11.10.1 light theme',()=>{
 // @primer/primitives/dist/css/functional/themes/light.css, verified from npm.
 const expected={bg:'#f6f8fa',panel:'#ffffff',fg:'#1f2328',muted:'#59636e',line:'#d1d9e0',accent:'#0969da',passed:'#1a7f37',failed:'#d1242f',running:'#9a6700',assist:'#9a6700',tbg:'#25292e'};
 for(const [name,value] of Object.entries(expected))assert.deepEqual(colour(name,'light'),resolve(value,'light'),name);
});
// #2390 owner decision: preserve dark exactly and report its existing failures.
// These exact ratios pin the existing defects; new or worsened defects fail.
const existingDarkFailures=[
 'other-status on repository other status bar: 3.422',
 'dim on bg: 3.026',
 'failed on bg status failed: 3.931',
 'dim on panel: 3.356',
 'failed on panel status failed: 4.341',
 'dim on panel2: 2.817',
 'failed on panel2: 4.219',
 'accent on panel2 status accent: 4.448',
 'failed on panel2 status failed: 3.676',
 'dim on .jump-option[aria-selected="true"]: 2.410',
 'failed on .jump-option[aria-selected="true"]: 3.609',
 'dim on .ms-row[aria-current="true"]: 2.713',
 'failed on .ms-row[aria-current="true"]: 4.062',
 'tfailed on log error highlight: 4.341',
];
for(const palette of ['light','dark'])test(`${palette}: contrast audit of every text/status token and surface`,t=>{
 const failures=[];
 const check=(name,surface,background)=>{const ratio=contrast(colour(name,palette),background);if(ratio<4.5)failures.push(`${name} on ${surface}: ${ratio.toFixed(3)}`);};
 const normal=[...textTokens.filter(name=>!name.startsWith('t')&&name!=='other-status'),'review'];
 check('other-status','repository other status bar',colour('panel',palette));
 for(const surface of ['bg','panel','panel2']){
  const background=colour(surface,palette);
  for(const name of normal)check(name,surface,background);
  for(const name of ['muted','accent','passed','failed','running','assist','merged','review']){
   const tint=resolve(token('state-tint',palette),palette);
   check(name,`${surface} status ${name}`,tinted(`var(--${name})`,tint,background,palette));
  }
 }
 // Selections and reason boxes can contain secondary text, links and status marks.
 for(const [selector,expression] of [...css.matchAll(/([^{}]+)\{[^{}]*background:\s*(color-mix\([^;]+\))[^{}]*\}/g)].map(m=>[m[1].trim(),m[2]])){
  if(expression.includes('currentColor'))continue;
  const background=over(resolve(expression,palette),colour('panel',palette));
  const names=selector.includes('.step-reason')?['fg','muted','accent',selector.includes('.held')?'running':'failed']
   :selector.includes('.chip')?['accent']:selector.includes('.repo-filter')||selector.includes('header nav')?['fg']
   :selector.includes('.issue-group')?['fg','muted']:normal;
  for(const name of names)check(name,selector,background);
 }
 for(const name of ['tfg','tmuted','taccent','tassist','tfailed'])check(name,'log',colour('tbg',palette));
 check('tfailed','log error highlight',tinted('var(--tfailed)',resolve(token('state-tint',palette),palette),colour('tbg',palette),palette));
 if(palette==='dark')for(const failure of failures)t.diagnostic('existing dark contrast below 4.5:1: '+failure);
 assert.deepEqual(failures,palette==='dark'?existingDarkFailures:[],'unexpected contrast below 4.5:1:\n'+failures.join('\n'));
});

test('Dracula color tokens remain unchanged',()=>{
 const expected={bg:'#282a36',panel:'#21222c',fg:'#f8f8f2',muted:'#b0b8d1',line:'#44475a',accent:'#bd93f9',passed:'#50fa7b',failed:'#ff5555',running:'#f0c040',assist:'#f0c040',merged:'#8be9fd',dim:'#6272a4',review:'#ff92d0'};
 for(const [name,value] of Object.entries(expected))assert.deepEqual(colour(name,'dark'),resolve(value,'dark'),name);
});
test('light-dark only receives color values',()=>{
 for(const match of css.matchAll(/light-dark\(/g)){
  const start=match.index+match[0].length;let end=start,depth=1;
  for(;depth;end++){if(css[end]==='(')depth++;if(css[end]===')')depth--;}
  for(const expression of split(css.slice(start,end-1)))assert.ok(Array.isArray(resolve(expression,'dark')),'light-dark requires colors: '+expression);
 }
});

// Read the winning declaration for each context, including its inherited fallback.
function contextual(selectors,property){
 for(const selector of selectors){
  const blocks=[...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].filter(m=>m[1].trim()===selector);
  for(const block of blocks.reverse()){
   const value=block[2].split(';').map(part=>part.trim()).find(part=>part.startsWith(property+':'));
   if(value)return value.slice(property.length+1).trim();
  }
 }
 assert.fail('missing '+property+' for '+selectors.join(', '));
}
test('light assist banner and status mark contrast on the log surface',()=>{
 for(const selectors of [
  ['.run-workspace .terminal .assist-banner','.assist-banner'],
  ['.run-workspace .terminal .assist-log-mark','.assist-mark'],
 ]){
  const foreground=resolve(contextual(selectors,'color'),'light');
  assert.ok(contrast(foreground,colour('tbg','light'))>=4.5,selectors[0]);
 }
});

test('light selectable dimmed rows retain text and status contrast',()=>{
 const opacity=Number(contextual(['[data-theme="light"] .repo-dimmed','.repo-dimmed'],'opacity'));
 for(const name of ['fg','muted','dim','accent','passed','failed','running','merged','review'])for(const surface of ['panel','panel2']){
  const foreground=[...colour(name,'light').slice(0,3),opacity],background=colour(surface,'light');
  assert.ok(contrast(over(foreground,background),background)>=4.5,name+' in dimmed row on '+surface);
 }
});
test('soft history fills retain 3:1 and hover or row focus restores full colour',()=>{
 assert.equal(contextual(['.bar:is(:hover, :focus-visible), .repos a.row:focus-visible .bar'],'background'),'currentColor');
 const fill=contextual(['.bar'],'background'),fallback=Number(fill.match(/--history-ink, (\d+)%/)[1]);
 for(const palette of ['dark','light'])for(const [kind,name] of [['passed','passed'],['failed','failed'],['running','running'],['other','other-status']]){
  let ink=fallback;
  for(const selector of ['.bar.'+kind,'[data-theme="'+palette+'"] .bar.'+kind])for(const block of css.matchAll(/([^{}]+)\{([^{}]*)\}/g))if(block[1].trim()===selector){
   const value=block[2].match(/--history-ink:\s*(\d+)%/);if(value)ink=Number(value[1]);
  }
  const mixed=percent=>resolve('color-mix(in srgb, var(--'+name+') '+percent+'%, var(--panel))',palette).map((value,index)=>index<3?Math.round(value):value),panel=colour('panel',palette);
  assert.ok(contrast(mixed(ink),panel)>=3,palette+' '+kind+' '+ink+'%');
  if(ink>50)assert.ok(contrast(mixed(ink-1),panel)<3,'use the softest whole-percent mix: '+palette+' '+kind);
 }
});

test('light backlog segment has status contrast on its panel',()=>{
 const foreground=resolve(contextual(['.segment-backlog'],'background'),'light');
 for(const surface of ['panel','panel2'])assert.ok(contrast(foreground,colour(surface,'light'))>=4.5,'backlog on '+surface);
});

test('light disabled labels retain the requested text contrast',()=>{
 for(const fallback of ['button:disabled','.pages > [aria-disabled]']){
  const opacity=Number(contextual(['[data-theme="light"] button:disabled, [data-theme="light"] .pages > [aria-disabled]',fallback],'opacity'));
  for(const surface of ['bg','panel','panel2']){
   const foreground=[...colour('muted','light').slice(0,3),opacity],background=colour(surface,'light');
   assert.ok(contrast(over(foreground,background),background)>=4.5,fallback+' on '+surface);
  }
 }
});
