import {inLane,runSelectedControls,runsDirectly} from './removal-controls.mjs';

export const controls=inLane('design-web',[
 {name:'address-keeps-one-query',file:'lists.js',from:'new URLSearchParams({q: value})',to:'new URLSearchParams({query: value})',failure:'is:open pri:high,medium milestone:#7'},
 {name:'counts-come-from-the-server',file:'lists.js',from:'counter.textContent = fmt(count);',to:'counter.textContent = fmt(page?.issues?.length || 0);',failure:'Open128'},
 {name:'live-keeps-the-priority-menu',file:'lists.js',from:'  priority?.paint(query, page?.counts?.priorities);',to:'  priority?.paint(query, page?.counts?.priorities); priority?.close();',failure:'open: true'},
 {name:'phone-scroll-stays-in-the-card',file:'issues.css',from:'.scroll { overflow-x: auto; }',to:'.scroll { overflow-x: visible; }',failure:'auto'},
]);
if(runsDirectly(import.meta.url))await runSelectedControls(controls);
