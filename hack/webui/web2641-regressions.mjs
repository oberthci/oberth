import assert from 'node:assert/strict';

export async function web2641Regressions(client, data, injection) {
 const fixture=data(), read=code=>client.evaluate(code);
 fixture.lists.issues.issues[60].priority='backlog';
 const run=fixture.lists.runs.runs[1];
 fixture.lists.runs.runs=[
  {...run,id:'overnight-failure',status:'failed',created_at:'2026-11-15T22:59:00Z',finished_at:'2026-11-15T23:00:00Z'},
  {...run,id:'yesterday-failure',status:'failed',created_at:'2026-11-15T22:00:00Z',finished_at:'2026-11-15T22:59:59Z'},
  {...run,id:'overnight-running',created_at:'2026-11-15T22:00:00Z'}];
 const script=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:injection(fixture)});
 try {
  await client.loaded('/issues?q=is:in-progress','.issues-table .row');
  const state=()=>read(`(async()=>{await screen.reading;return {
   query:q.value.trim(),url:new URL(location.href).searchParams.get('q').trim(),
   priority:Object.fromEntries(designReads.filter(([kind])=>kind==='issues').at(-1)[1]).priority||null,
   ids:[...document.querySelectorAll('.issues-table .row')].map(row=>row.dataset.key),
   count:[...document.querySelectorAll('.tab')].find(tab=>tab.textContent.includes('In progress')).querySelector('.cnt').textContent,
   summary:document.querySelector('.combo b').textContent};})()`);
  const initial=await state();
  assert.deepEqual(initial.ids,['601','541']);
  await read('document.querySelector(".combo").click()');
  await read('document.querySelector("#priority-options input").click();screen.reading');
  assert.deepEqual((await state()).ids,['601']);
  await read('document.querySelector("#priority-options input").click();screen.reading');
  assert.deepEqual(await state(),initial,'In progress Any restores the unfiltered query, URL, counts and backlog row');
  for(const [priority,ids,summary] of [['backlog',['541'],'Backlog'],['medium,backlog',['601','541'],'Medium, Backlog']]) {
   await client.loaded('/issues?q='+encodeURIComponent('is:in-progress pri:'+priority),'.issues-table .thead');
   const got=await state();
   assert.deepEqual(got.ids,ids,'explicit backlog priorities survive copied links');
   assert.equal(got.priority,priority);
   assert.equal(got.count,String(ids.length));
   assert.equal(got.summary,summary);
   assert.equal(got.query,got.url);
   await read('document.querySelector(".combo").click();document.querySelector("#priority-options input").click();screen.reading');
   assert.equal((await state()).priority,'high,'+priority,'visible switch keeps an explicit backlog selection');
  }
  await client.loaded('/status','.server-facts [data-key=runs]');
  await read('screen.reading');
  assert.equal(await read('document.querySelector(".server-facts [data-key=runs]").parentElement.textContent'),'2, 1 failed',
   'Status includes overnight failures and ongoing runs in one daily population');
  assert.equal(await read('designReads.filter(([kind])=>kind==="runs").length'),1,'daily facts use one snapshot');
  await read('document.querySelector(".server-facts [data-key=runs]").click();screen.reading');
  assert.deepEqual(await read('[...document.querySelectorAll(".runs-table .row")].map(row=>row.dataset.key)'),['overnight-failure'],
   'Failed today link opens the counted failures');
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:script.identifier});}
}
