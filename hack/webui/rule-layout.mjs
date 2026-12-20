import {check} from './cdp.mjs';
import {headerLabel} from './header-labels.mjs';
import {ruleGeometry} from './rule-geometry.mjs';
import {ruleCoverage,ruleFailures} from './rule-assertions.mjs';

// Every page rule on the page as it is now; the lanes choose pages, widths and themes.
export async function ruleLayout(client,context) {
 const facts=await client.evaluate('('+ruleGeometry.toString()+')('+headerLabel.toString()+')');
 const failures=[...ruleCoverage(facts,context.path),...ruleFailures(facts)];
 check(!failures.length,'UI layout rules '+JSON.stringify({context,failures}));
 return facts;
}
