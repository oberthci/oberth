import assert from 'node:assert/strict';
import {cp,mkdir,readFile,writeFile} from 'node:fs/promises';
import {resolve} from 'node:path';
import {spawnSync} from 'node:child_process';
import {pathToFileURL} from 'node:url';

export const controls=[
 {name:'light-first-visit',file:'theme.js',from:'themeChoice || "light"',to:'themeChoice || "dark"',test:'theme',failure:'first visit stays light'},
 {name:'actual-theme-click',file:'app.js',from:'dataset.theme === "dark" ? "light" : "dark"',to:'dataset.theme === "dark" ? "dark" : "light"',test:'theme',failure:'click toggles the actual theme'},
 {name:'remember-choice',file:'theme.js',from:'localStorage.setItem("oberth.theme", value);',to:'',test:'theme',failure:'click toggles the actual theme'},
 {name:'saved-dark-choice',file:'theme.js',from:'if (themes.includes(saved)) themeChoice = saved;',to:'',test:'theme',failure:'a saved dark choice stays dark'},
 {name:'unknown-is-no-choice',file:'theme.js',from:'if (themes.includes(saved))',to:'if (saved)',test:'theme',failure:'removed or unknown stored values default to light'},
 {name:'bootstrap-before-styles',file:'index.html',from:'<script src="/assets/theme.js"></script>',to:'<script src="/assets/theme.js" defer></script>',test:'theme',failure:'theme bootstrap runs before styles'},
 {name:'selected-light-palette',file:'app.css',from:'--bg: light-dark(#eceef5,',to:'--bg: light-dark(#e6eaef,',test:'contrast',failure:'shared restyle palette matches the selected design'},
 {name:'dark-window-header',file:'app.css',from:'--panel2: light-dark(#f7f8fb, #262b39);',to:'--panel2: light-dark(#f7f8fb, #44475a);',test:'contrast',failure:'dark: text, semantic badges'},
 {name:'badge-fill',file:'app.css',from:'--fill-passed: light-dark(#e7f4ed,',to:'--fill-passed: light-dark(#0b6142,',test:'contrast',failure:'light: text, semantic badges'},
 {name:'dark-badge-fill',file:'app.css',from:'--fill-failed: light-dark(#fcebef, #402b38);',to:'--fill-failed: light-dark(#fcebef, #ff5555);',test:'contrast',failure:'dark: text, semantic badges'},
 {name:'dark-history-fill',file:'app.css',from:'--history-passed: light-dark(#28835c, #538b72);',to:'--history-passed: light-dark(#28835c, #2b3a34);',test:'contrast',failure:'history bars meet 3:1'},
 {name:'light-history-fill',file:'app.css',from:'--history-passed: light-dark(#28835c,',to:'--history-passed: light-dark(#aaffaa,',test:'contrast',failure:'history bars meet 3:1'},
 {name:'shared-badge-fill',file:'app.css',from:'background: var(--state-fill);',to:'background: transparent;',test:'contrast',failure:'semantic badge rules share fills'},
 {name:'dark-disabled-text',file:'app.css',from:'button:disabled { cursor: wait; }',to:'button:disabled { cursor: wait; opacity: .48; }',test:'contrast',failure:'all stylesheet text tokens'},
 {name:'dark-muted-row-text',file:'issues.css',from:'.ms-row.quiet, .ms-row.quiet .ms-count { color: var(--muted); }',to:'.ms-row.quiet, .ms-row.quiet .ms-count { color: var(--dim); }',test:'contrast',failure:'all stylesheet text tokens'},
 {name:'dark-log-highlight',file:'app.css',from:'--log-error-tint: 9%;',to:'--log-error-tint: 40%;',test:'contrast',failure:'dark: text, semantic badges'},
 {name:'tinted-tabs',file:'issues.css',from:'background: var(--strip); --dim:',to:'background: var(--panel); --dim:',test:'contrast',failure:'palette is centralized'},
 {name:'selected-row',file:'app.css',from:'color-mix(in srgb, var(--selected) 50%, var(--panel)); background-origin',to:'var(--panel); background-origin',test:'contrast',failure:'palette is centralized'},
 {name:'non-root-light-dark',file:'runs.css',from:'.loghead { background: light-dark(var(--panel2), transparent);',to:'.loghead { background: light-dark(9%, transparent);',test:'contrast',failure:'light-dark only receives color values'},
 {name:'assist-log-surface',file:'runs.css',from:'.run-workspace .terminal .assist-banner { color: var(--tmuted); }',to:'.run-workspace .terminal .assist-banner { color: var(--muted); }',test:'contrast',failure:'assist log text and marks retain contrast'},
 {name:'progress-runs-colour',file:'issues.css',from:'.segment-progress { background: var(--running); }',to:'.segment-progress { background: var(--line); }',test:'contrast',failure:'milestone progress fills done and in progress'},
 {name:'progress-track-gap',file:'issues.css',from:'display: inline-flex; gap: 1px; width: 36px;',to:'display: inline-flex; gap: 0px; width: 36px;',test:'contrast',failure:'milestone progress fills done and in progress'},
 {name:'step-row-divider',file:'runs.css',from:'border-top: 1px solid var(--inner-line);',to:'border-top: 1px solid var(--line);',test:'contrast',failure:'palette is centralized'},
 {name:'neutral-badge-border',file:'app.css',from:'--badge-border: light-dark(color-mix(in srgb, currentColor 12%, transparent)',to:'--badge-border: light-dark(color-mix(in srgb, currentColor 100%, transparent)',test:'contrast',failure:'shared restyle palette matches the selected design'},
 {name:'neutral-label-background',file:'app.css',from:'--issue-label-fill: light-dark(color-mix(in srgb, currentColor 5%, var(--panel))',to:'--issue-label-fill: light-dark(color-mix(in srgb, currentColor 90%, var(--panel))',test:'contrast',failure:'shared restyle palette matches the selected design'},
];
if(import.meta.url===pathToFileURL(process.argv[1]).href){
const root=resolve(process.env.OBERTH_UI_ARTIFACTS||'.cache/webui','theme-controls');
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
}
