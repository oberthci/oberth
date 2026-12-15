import {runControls} from './removal-controls.mjs';
await runControls('upstreams',[
 {name:'palette-glyph-preserved',file:'theme.js',from:'if (button) { button.setAttribute("aria-label", "Theme: " + value); button.setAttribute("title", "Theme: " + value); }',to:'if (button) button.textContent = "Theme: " + value;',failure:'click did not switch and save the actual theme'},
 {name:'subset-count-visible',file:'upstreams.js',from:'count.hidden = all;',to:'count.hidden = true;',failure:'upstream glyph count must appear only for a subset'},
 {name:'glyph-contrast',file:'app.css',from:'padding: 0 8px; color: var(--accent);',to:'padding: 0 8px; color: var(--line);',failure:'theme contrast below its minimum'},
 {name:'one-phone-row',file:'app.css',from:'header { flex-wrap: nowrap; gap: 3px; padding: 0 8px; }',to:'header { flex-wrap: wrap; gap: 3px; padding: 0 8px; } header nav { flex-basis: 100% !important; }',failure:'header must stay on one line without overlap at 320px and wider'},
]);
