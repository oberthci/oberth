import {headerLabel} from './header-labels.mjs';
import {check} from './cdp.mjs';
import {ruleGeometry} from './rule-geometry.mjs';
import {ruleFailures} from './rule-assertions.mjs';

export async function ruleFixtures(client) {
 const {frameTree}=await client.cdp('Page.getFrameTree');
 await client.cdp('Page.setDocumentContent',{frameId:frameTree.frame.id,html:`<!doctype html><style>
  *{box-sizing:border-box}body{margin:8px;font:13px monospace}.row{display:flex;align-items:center;gap:8px;height:37px;white-space:nowrap}
  .runs{width:200px;overflow:auto}.jump-list{width:180px}.page-fact span{display:inline-block}
 </style><header><div id="header-jump"><input placeholder="Jump" style="width:180px"></div></header><main><div aria-label="Run views"><a class="ltab" href="about:blank" aria-current="page">All runs<b>1</b></a></div><div class="runs"><a class="row"><span>api</span><span class="state">passed</span></a></div>
 <div class="row page-fact"><span>Version</span><span>1</span></div><div class="jump-list">Open issue</div><div class="effective-settings"><span class="muted">observed</span></div><p class="run-trigger">schedule nightly · by worker</p><section class="issue"><span class="field-key">Agent</span></section><p class="summary-text">Step failed: exit 2</p><p class="blocked-reason">Needs help</p><p class="holder-name">Agent</p><div id="notice">Request refused. Ask an administrator.</div></main>`});
 const controls=[];
 const read=async()=>ruleFailures(await client.evaluate('('+ruleGeometry.toString()+')(undefined,'+headerLabel.toString()+')'));
 check(!(await read()).length,'valid rule fixture must pass');
 for(const [rule,change,restore] of [
  ['G4',`document.querySelector('.summary-text').style.fontSize='10px'`,`document.querySelector('.summary-text').style.fontSize=''`],
  ['G5',`document.querySelector('.field-key').textContent='Holder'`,`document.querySelector('.field-key').textContent='Agent'`],
  ['G3',`document.querySelector('.state').textContent='invented status'`,`document.querySelector('.state').textContent='passed'`],
  ...['.summary-text','.blocked-reason','.holder-name','#notice','.effective-settings .muted','.run-trigger'].map(selector=>['G4',`document.querySelector('${selector}').style.cssText='width:20px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis'`,`document.querySelector('${selector}').removeAttribute('style')`]),
  ['G4',`document.querySelector('.summary-text').style.cssText='width:20px;white-space:nowrap;overflow:hidden;text-overflow:clip'`,`document.querySelector('.summary-text').removeAttribute('style')`],
  ['G8',`document.querySelector('.state').setAttribute('aria-label','upstream · SHA256:fixture')`,`document.querySelector('.state').removeAttribute('aria-label')`],
  ['G6',`document.querySelector('.ltab b').textContent='2'`,`document.querySelector('.ltab b').textContent='1'`],
  ...['title','aria-label'].map(attribute=>['G8',`document.querySelector('.runs .row').setAttribute('${attribute}','upstream · SHA256:fixture')`,`document.querySelector('.runs .row').removeAttribute('${attribute}')`]),
  ['G10',`document.querySelector('input').placeholder='Jump to a repository, branch or run';document.querySelector('input').style.width='40px'`,`document.querySelector('input').placeholder='Jump';document.querySelector('input').style.width='180px'`],
  ['G6',`document.querySelector('.ltab').href='about:blank?view=wrong'`,`document.querySelector('.ltab').href='about:blank'`],
  ['G1',`document.querySelector('.row').style.cssText='height:auto;display:block;white-space:normal';document.querySelector('.row span').innerHTML='api<br>extra'`,`document.querySelector('.row').removeAttribute('style');document.querySelector('.row span').textContent='api'`],
  ['G2',`document.querySelector('.runs .row').style.width='600px'`,`document.querySelector('.runs .row').style.width=''`],
  ['G2',`document.querySelector('.jump-list').style.width='2000px'`,`document.querySelector('.jump-list').style.width=''`],
 ]){
  await client.evaluate(change);check((await read()).some(f=>f.rule===rule),'removed '+rule+' fix must fail');
  await client.evaluate(restore);check(!(await read()).length,'restored '+rule+' fixture must pass');
  controls.push(rule);
 }
 return {valid:'PASS',removedFixes:controls};
}
