import {runControls} from './removal-controls.mjs';
await runControls('issue-lease',[
 {name:'stuck-holder',file:'issues.css',from:' .issues.lens-idle .holder { display: none; }',to:'',failure:'Idle must hide holders at narrow widths and keep quiet ages'},
 {name:'idle-activity',file:'issues.css',from:'.issues.lens-idle .touched { display: block; }',to:'',failure:'Idle must hide holders at narrow widths and keep quiet ages'},
 {name:'agent-count',file:'milestones.js',from:'choice.view === "working" ? agents : number(hits)',to:'choice.view === "working" ? number(hits) + " · " + number(counts.agents) + " agents" : number(hits)',failure:'milestone must count and pluralise agents once'},
 {name:'agent-plural',file:'milestones.js',from:'counts.agents === 1 ? " agent" : " agents"',to:'false ? " agent" : " agents"',failure:'milestone must count and pluralise agents once'},
].filter(control=>!process.argv[2]||process.argv[2]===control.name));
