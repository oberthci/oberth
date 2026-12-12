import {check} from './cdp.mjs';
import {headerLabel} from './header-labels.mjs';
import {ruleGeometry} from './rule-geometry.mjs';
import {ruleFailures} from './rule-assertions.mjs';

// The matrix and input generators share predicates; each owns its input space.
export async function measureRuleLayout(client,{rowProfile,release}={}) {
 const facts=await client.evaluate('(()=>{'+(release?`document.querySelector('#server .ver').textContent=${JSON.stringify(release)};dispatchEvent(new Event('resize'));`:'')+'return ('+ruleGeometry.toString()+')(undefined,'+headerLabel.toString()+','+JSON.stringify({rowProfile})+')})()');
 const failures=ruleFailures(facts).filter(finding=>['G1','G2','G10'].includes(finding.rule)||finding.rule==='G4'&&finding.kind==='status-chip');
 return {targets:facts.targets.rows,rows:facts.rows.length,regions:facts.regions.length,labels:facts.labels.length,failures};
}

export async function ruleLayout(client,context) {
 const result=await measureRuleLayout(client,context);
 check(result.targets>0&&result.regions>0&&result.labels>=5,'layout measurement floor '+JSON.stringify({context,...result}));
 check(!result.failures.length,'UI layout rules '+JSON.stringify({context,...result}));
 return result;
}
