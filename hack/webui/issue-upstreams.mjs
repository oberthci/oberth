import {pathToFileURL} from 'node:url';
import {writeFile} from 'node:fs/promises';
import {launch,check,step} from './cdp.mjs';

export async function issueUpstreams(options = {}) {
 const client=await launch({...options,token:'valid'});
 try {
  step('scoped viewer opens administrator issue');
  await client.loaded('/issues', '.issues-table a.row', 30000);
  check(await client.evaluate(`document.querySelector('.issues-table a.row').textContent.includes('Scoped administrator task')`), 'scoped viewer cannot discover administrator issue');
  await client.loaded('/issues/1', '.issue h1', 30000);
  check(await client.evaluate(`document.querySelector('.issue h1').textContent === '#1 Scoped administrator task'`), 'scoped viewer cannot render administrator issue');
  const issue=await client.evaluate(`fetch('/api/issues/1',{headers:{Authorization:'Bearer '+localStorage.getItem('oberth.token')}}).then(async response=>({status:response.status,issue:await response.json()}))`);
  check(issue.status===200 && issue.issue.upstream==='origin', 'scoped viewer cannot read defaulted upstream through API');
  client.checkFatal();
  await writeFile(client.artifacts+'/issue-upstreams.json',JSON.stringify({id:issue.issue.id,upstream:issue.issue.upstream,title:issue.issue.title})+'\n');
  return issue.issue.id;
 } finally {
  await client.close();
 }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
 try {
  await issueUpstreams();
  console.log('Issue upstream browser assertions passed.');
 } catch (error) {
  console.error('ui-browser: FAIL ('+error.message+')');
  process.exitCode=1;
 }
}
