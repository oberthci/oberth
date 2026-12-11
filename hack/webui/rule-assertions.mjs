export const runWords=['queued','running','passed','failed','cancelled'];
export const stepWords=['pending','queued','running','held','passed','failed','skipped','unknown'];

// Each rule consumes the same geometry; no rule gets its own page reload.
export function ruleFailures(facts) {
 const failures=[];
 for(const row of facts.rows)if(!row.oneLine||!row.beside||row.sideways)failures.push({rule:'G1',...row});
 for(const region of facts.regions)if(region.scroll>region.client+1||region.left<-.5||region.right>facts.regions[0].client+.5)failures.push({rule:'G2',...region});
 for(const word of facts.words)if(!(word.step?stepWords:runWords).includes(word.text))failures.push({rule:'G3',...word});
 for(const message of facts.messages)if(message.ellipsis||!message.whole)failures.push({rule:'G4',...message});
 for(const count of facts.counts)if(!Number.isInteger(count.count)||count.count!==count.rows||!count.destination)failures.push({rule:'G6',...count});
 for(const exposure of facts.exposures)failures.push({rule:'G8',...exposure});
 for(const label of facts.labels)if(!label.whole||label.breaks.length)failures.push({rule:'G10',...label});
 return failures;
}

export function heldVocabulary(sources) {
 const failures=[];
 for(const [path,text] of Object.entries(sources)){
  if(/held for debugging|live debugging hold/.test(text))failures.push({rule:'G5',path,reason:'use held for a fix consistently'});
 }
 return failures;
}

export function legacyURLs(sources) {
 const failures=[];
 for(const [path,text] of Object.entries(sources)){
  const legacyIssues=/\bissueFilterView\b|const\s+issueChoice\s*=[^;]*["'](?:state|work_status|stale)["']/;
  const aliasRunLink=/["']\/runs\?["']\s*\+\s*params\(\{\s*repo\s*[:,}]|["']\/runs\?repo=/;
  const aliasRunRead=/(?:get|has|delete)\(["']repo["']\)/;
  if(legacyIssues.test(text)||aliasRunLink.test(text)||(/(?:run-views|app)\.js$/.test(path)&&aliasRunRead.test(text)))failures.push({rule:'G11',path});
 }
 return failures;
}
