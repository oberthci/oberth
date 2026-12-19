import {runSelectedControls,runsDirectly} from './removal-controls.mjs';
export const controls=[
 {"only":"run-views","name":"optional-repository-facts","file":"run-views.js","from":"readRepository(selected[0]).catch(error => { repositoryError = error; return null; })","to":"readRepository(selected[0])","failure":"optional repository facts failure must retain the runs list"},
 {"only":"run-views","name":"side-selected-only","file":"run-views.js","from":"const members = repos.repositories.filter(repo => visibleRepo(repo.repo));","to":"const members = repos.repositories.filter(repo => visibleRepo(repo.repo) && selected.includes(repo.repo));","failure":"current failure counts disagree"},
 {"only":"run-views","name":"runs-early-paint","file":"run-views.js","failure":"Runs half-painted after a refused list read","from":"  const [page, repository] = await Promise.all([upstreamRuns({limit: 50,","to":"  replace(tabs, [h(\"div\", {}, \"early tabs\")]);\n  const [page, repository] = await Promise.all([upstreamRuns({limit: 50,"},
 {"only":"run-views","name":"optional-facts-explanation","file":"run-views.js","from":"if (reason || repositoryError)","to":"if (reason)","failure":"optional repository facts failure must explain the missing attention facts once"},
];
if(runsDirectly(import.meta.url))await runSelectedControls(controls);
