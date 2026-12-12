import {runControls} from './removal-controls.mjs';
await runControls('issue-followup',[
 {name:'issue-repository-destination',file:'jump.js',from:'pageName === "issues" ? issueViewURL(choice, {repo: repo.repo}) : "/runs?" + params({repos: repo.repo})',to:'"/runs?" + params({repos: repo.repo})',failure:'repository Jump lost issue filters'},
]);
