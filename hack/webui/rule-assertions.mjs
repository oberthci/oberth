// Each rule consumes the same geometry; no rule gets its own page reload.
export function ruleFailures(facts) {
 const failures=[];
 for(const row of facts.rows)if(!row.oneLine||!row.beside)failures.push({rule:'G1',...row});
 for(const region of facts.regions)if(region.scroll>region.client+1||region.left<-.5||region.right>facts.regions[0].client+.5)failures.push({rule:'G2',...region});
 return failures;
}
