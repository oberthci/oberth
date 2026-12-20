import {runUnitControls,runsDirectly} from './removal-controls.mjs';

export const controls=[
 {name:'light-first-visit',file:'theme.js',from:'themeChoice || "light"',to:'themeChoice || "dark"',test:'theme',failure:'first visit stays light regardless of the system without saving a choice'},
 {name:'actual-theme-click',file:'app.js',from:'dataset.theme === "dark" ? "light" : "dark"',to:'dataset.theme === "dark" ? "dark" : "light"',test:'theme',failure:'click toggles the actual theme, remembers it on reload and ignores later system changes'},
 {name:'remember-choice',file:'theme.js',from:'localStorage.setItem("oberth.theme", value);',to:'',test:'theme',failure:'click toggles the actual theme, remembers it on reload and ignores later system changes'},
 {name:'saved-dark-choice',file:'theme.js',from:'if (themes.includes(saved)) themeChoice = saved;',to:'',test:'theme',failure:'a saved dark choice stays dark on either system'},
 {name:'unknown-is-no-choice',file:'theme.js',from:'if (themes.includes(saved))',to:'if (saved)',test:'theme',failure:'removed or unknown stored values default to light without becoming a choice'},
 {name:'bootstrap-before-styles',file:'index.html',from:'<script src="/assets/theme.js"></script>',to:'<script src="/assets/theme.js" defer></script>',test:'theme',failure:'theme bootstrap runs before styles and deferred application scripts'},
 {name:'selected-light-palette',file:'app.css',from:'--bg: light-dark(#eceef5,',to:'--bg: light-dark(#e6eaef,',test:'contrast',failure:'shared restyle palette matches the selected design'},
 {name:'dark-window-header',file:'app.css',from:'--panel2: light-dark(#f7f8fb, #262b39);',to:'--panel2: light-dark(#f7f8fb, #44475a);',test:'contrast',failure:'dark: text, semantic badges, selections and top bar meet 4.5:1'},
 {name:'badge-fill',file:'app.css',from:'--fill-passed: light-dark(#e7f4ed,',to:'--fill-passed: light-dark(#0b6142,',test:'contrast',failure:'light: text, semantic badges, selections and top bar meet 4.5:1'},
 {name:'dark-badge-fill',file:'app.css',from:'--fill-failed: light-dark(#fcebef, #402b38);',to:'--fill-failed: light-dark(#fcebef, #ff5555);',test:'contrast',failure:'dark: text, semantic badges, selections and top bar meet 4.5:1'},
 {name:'light-history-fill',file:'app.css',from:'--history-passed: light-dark(#28835c,',to:'--history-passed: light-dark(#aaffaa,',test:'contrast',failure:'history bars meet 3:1 in both themes and failed has a darker lightness'},
 {name:'shared-badge-fill',file:'app.css',from:'background: var(--state-fill);',to:'background: transparent;',test:'contrast',failure:'semantic badge rules share fills and borders across themes and run identity'},
 {name:'dark-disabled-text',file:'app.css',from:'button:disabled { cursor: wait; }',to:'button:disabled { cursor: wait; opacity: .48; }',test:'contrast',failure:'disabled text, tab strip and step dividers keep their colours'},
 {name:'dark-log-highlight',file:'app.css',from:'--log-error-tint: 9%;',to:'--log-error-tint: 40%;',test:'contrast',failure:'dark: text, semantic badges, selections and top bar meet 4.5:1'},
 {name:'tinted-tabs',file:'issues.css',from:'background: var(--strip); --dim:',to:'background: var(--panel); --dim:',test:'contrast',failure:'disabled text, tab strip and step dividers keep their colours'},
 {name:'non-root-light-dark',file:'runs.css',from:'.loghead { background: light-dark(var(--panel2), transparent);',to:'.loghead { background: light-dark(9%, transparent);',test:'contrast',failure:'light-dark only receives color values'},
 {name:'assist-log-surface',file:'runs.css',from:'.run-workspace .terminal .assist-banner { color: var(--tmuted); }',to:'.run-workspace .terminal .assist-banner { color: var(--muted); }',test:'contrast',failure:'assist log text and marks retain contrast on their actual terminal surface'},
 {name:'step-row-divider',file:'runs.css',from:'border-top: 1px solid var(--inner-line);',to:'border-top: 1px solid var(--line);',test:'contrast',failure:'disabled text, tab strip and step dividers keep their colours'},
 {name:'neutral-badge-border',file:'app.css',from:'--badge-border: light-dark(color-mix(in srgb, currentColor 12%, transparent)',to:'--badge-border: light-dark(color-mix(in srgb, currentColor 100%, transparent)',test:'contrast',failure:'shared restyle palette matches the selected design'},
 {name:'neutral-label-background',file:'app.css',from:'--issue-label-fill: light-dark(color-mix(in srgb, currentColor 5%, var(--panel))',to:'--issue-label-fill: light-dark(color-mix(in srgb, currentColor 90%, var(--panel))',test:'contrast',failure:'shared restyle palette matches the selected design'},
];
if(runsDirectly(import.meta.url))await runUnitControls('theme',controls);
