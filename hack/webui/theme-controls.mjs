import assert from 'node:assert/strict';
import {cp,mkdir,readFile,writeFile} from 'node:fs/promises';
import {resolve} from 'node:path';
import {spawnSync} from 'node:child_process';

const root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','theme-controls');
const controls=[
 {name:'system-first-visit',file:'theme.js',from:'themeChoice || (themeMedia.matches ? "dark" : "light")',to:'"dark"',test:'theme',failure:'first visit follows light/dark system'},
 {name:'system-live-change',file:'theme.js',from:'if (!themeChoice) paintTheme();',to:'',test:'theme',failure:'first visit follows light/dark system'},
 {name:'actual-theme-click',file:'app.js',from:'dataset.theme === "dark" ? "light" : "dark"',to:'dataset.theme === "dark" ? "dark" : "light"',test:'theme',failure:'click toggles the actual theme'},
 {name:'remember-choice',file:'theme.js',from:'localStorage.setItem("oberth.theme", value);',to:'',test:'theme',failure:'click toggles the actual theme'},
 {name:'unknown-is-no-choice',file:'theme.js',from:'if (themes.includes(saved))',to:'if (saved)',test:'theme',failure:'removed or unknown stored values follow the system'},
 {name:'bootstrap-before-styles',file:'index.html',from:'<script src="/assets/theme.js"></script>',to:'<script src="/assets/theme.js" defer></script>',test:'theme',failure:'theme bootstrap runs before styles'},
 {name:'published-primer-value',file:'app.css',from:'--accent: light-dark(#0861c9,',to:'--accent: light-dark(#6842b7,',test:'contrast',failure:'light tokens retain Primer neutrals'},
 {name:'light-chip-tint',file:'app.css',from:'--state-tint: 1%;',to:'--state-tint: 12%;',test:'contrast',failure:'light: contrast audit'},
 {name:'light-header-surface',file:'app.css',from:'light-dark(#eff2f5, color-mix(in srgb, var(--line) 35%, var(--panel)))',to:'color-mix(in srgb, var(--line) 35%, var(--panel))',test:'contrast',failure:'light: contrast audit'},
 {name:'light-selected-surface',file:'app.css',from:'--jump-tint: 1%;',to:'--jump-tint: 18%;',test:'contrast',failure:'light: contrast audit'},
 {name:'dark-palette',file:'app.css',from:'#282a36',to:'#282a37',test:'contrast',failure:'Dracula color tokens remain unchanged'},
 {name:'log-link-contrast',file:'app.css',from:'--taccent: #bd93f9;',to:'--taccent: #0969da;',test:'contrast',failure:'light: contrast audit'},
];
controls.push(
 {name:'calm-surface',file:'app.css',from:'--panel: light-dark(#f6f8fa,',to:'--panel: light-dark(#ffffff,',test:'contrast',failure:'light tokens retain Primer neutrals'},
 {name:'badge-fill',file:'app.css',from:'--state-fill: #dafbe1;',to:'--state-fill: #187431;',test:'contrast',failure:'passed badge text'},
 {name:'badge-border',file:'app.css',from:'border: 1px solid light-dark(color-mix(in srgb, currentColor 40%, transparent), currentColor);',to:'border: 1px solid currentColor;',test:'contrast',failure:'badge border is a soft decoration'},
 {name:'inner-divider',file:'app.css',from:'--inner-line: light-dark(color-mix(in srgb, var(--line) 70%, transparent), var(--line));',to:'--inner-line: var(--line);',test:'contrast',failure:'inner lines use Primer muted border alpha'},
);
controls.push(
 {name:'neutral-fill',file:'app.css',from:'--state-fill: color-mix(in srgb, var(--muted) 6%, var(--panel));',to:'--state-fill: color-mix(in srgb, var(--muted) 12%, var(--panel));',test:'contrast',failure:'neutral light badges use half fills'},
 {name:'neutral-border',file:'app.css',from:'.state:not(.passed, .closed, .online, .failed, .running, .held, .working, .merged, .released) { border-color: color-mix(in srgb, currentColor 20%, transparent); }',to:'.state:not(.passed, .closed, .online, .failed, .running, .held, .working, .merged, .released) { border-color: color-mix(in srgb, currentColor 40%, transparent); }',test:'contrast',failure:'neutral light badges use half fills'},
);
const sources=new Map();
for(const control of controls)sources.set(control.file,await readFile(new URL('../../internal/api/ui/'+control.file,import.meta.url),'utf8'));
const results=[];
for(const control of controls){
 const path=resolve(root,control.name);
 await mkdir(path+'/hack/webui',{recursive:true});await mkdir(path+'/internal/api',{recursive:true});
 await cp(new URL('../../internal/api/ui/',import.meta.url),path+'/internal/api/ui',{recursive:true});
 const unit=control.test+'-unit.mjs';await cp(new URL('./'+unit,import.meta.url),path+'/hack/webui/'+unit);
 const source=sources.get(control.file);assert.equal(source.split(control.from).length,2,'missing/ambiguous control: '+control.name);
 await writeFile(path+'/internal/api/ui/'+control.file,source.replace(control.from,control.to));
 const run=spawnSync(process.execPath,['--test',path+'/hack/webui/'+unit],{encoding:'utf8'}),output=run.stdout+run.stderr;
 await writeFile(path+'/failure.log',output);
 assert.equal(run.status,1,control.name+' must fail');assert.ok(output.includes(control.failure),control.name+' missed its deciding assertion');
 await writeFile(path+'/internal/api/ui/'+control.file,source);
 const restored=spawnSync(process.execPath,['--test',path+'/hack/webui/'+unit],{encoding:'utf8'});
 await writeFile(path+'/restored.log',restored.stdout+restored.stderr);assert.equal(restored.status,0,control.name+' must pass after restoring');
 results.push({name:control.name,removed:'FAIL',restored:'PASS',assertion:control.failure});
 console.log('Removal control passed: '+control.name);
}
for(const [file,source] of sources)assert.equal(await readFile(new URL('../../internal/api/ui/'+file,import.meta.url),'utf8'),source,'source changed: '+file);
await writeFile(root+'/results.json',JSON.stringify(results,null,2)+'\n');
