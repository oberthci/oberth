import {runControls} from './removal-controls.mjs';
await runControls('progress',[
 {name:'hold-free-header',file:'run.js',from:'return [line, !hasReason && stepRefusal ?',to:'return [line, !hold && unavailable ? h("p", {class: "step-action-status muted"}, unavailable) : null, !hasReason && stepRefusal ?',failure:'native step invented a status sentence'},
]);
