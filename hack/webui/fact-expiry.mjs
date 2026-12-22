import {check} from './cdp.mjs';

const fixture = `
 const baseFetch = fetch, query = new URLSearchParams(location.search);
 const day = query.has("midnight"), start = day ? +new Date(2026, 10, 16, 23, 59, 20) : Date.parse("2026-11-16T19:00:00Z");
 const claimEnd = start + 40_000;
 const skew = Number(query.get("skew")) * 3_600_000;
 let elapsed = 0, claimed = !query.has("unclaimed"), pending, waiting, cursor = 0, holdStep;
 const eventOnly = query.has("unclaimed");
 Date.now = () => start + elapsed + skew;
 performance.now = () => elapsed;
 const timers = new Map(), nativeTimeout = setTimeout, nativeClear = clearTimeout;
 let timerID = 0;
 window.setTimeout = (run, delay, ...args) => {
  if (run.name !== "refreshTimes") return nativeTimeout(run, delay, ...args);
  const id = --timerID;
  timers.set(id, {at:elapsed + delay, run});
  return id;
 };
 window.clearTimeout = id => id < 0 ? timers.delete(id) : nativeClear(id);
 const reads = [];
 const eventReady = () => pending ? Promise.resolve() : new Promise(resolve => { waiting = resolve; });
 window.expiryFixture = {
  reads, async tick(ms) {
   const end = elapsed + ms;
   while (timers.size) {
    const [id, timer] = timers.entries().next().value;
    if (timer.at > end) break;
    elapsed = timer.at;
    timers.delete(id);
    await timer.run();
    await screen.reading;
   }
   elapsed = end;
  },
  becameVisible() { delete document.hidden; document.dispatchEvent(new Event("visibilitychange")); return screen.reading; },
  async emit(kind, issueID, deliver) {
   await eventReady();
   const respond = pending; pending = null;
   claimed ||= deliver;
   respond({id: ++cursor, kind, issue_id: issueID, repo:"origin/team/app", ref:"refs/heads/main"});
   await eventReady();
  }
 };
 const issue = () => {
  const end = new Date(claimEnd).toISOString(), active = !day && claimed && (eventOnly || start + elapsed < claimEnd);
  const lock = {agent:"builder", acquired_at:new Date(claimEnd - 3_600_000).toISOString(),
   expires_at:end, seconds_left:eventOnly ? 3600 : Math.ceil((claimEnd - start - elapsed) / 1000)};
  return {id:77, title:"Adjust the example", body:"Preserve this text", kind:"manual", occurrences:1,
   priority:"medium", created_at:new Date(start).toISOString(), state:"open", view: active ? "in-progress" : claimed ? "idle" : "todo",
   repo: claimed ? "origin/team/app" : "", branch: claimed ? "refs/heads/fix/77-example" : "",
   lock:active ? lock : null, last_worker:claimed && !active ? lock : null, agent:claimed ? "builder" : null,
   lease_expires_at:active ? end : null, lease_seconds:3600};
 };
 window.fetch = (input, options) => {
  const url = new URL(input, location.href);
  if (url.pathname === "/api/events/wait") return new Promise((resolve, reject) => {
   pending = event => resolve(Response.json({events:[event], next_after_id:cursor}));
   waiting?.(); waiting = null;
   options.signal.addEventListener("abort", () => {pending = null; reject(options.signal.reason);}, {once:true});
  });
  const reply = value => { reads.push(url.pathname); return Promise.resolve(Response.json(value)); };
  if (url.pathname === "/api/issues/77") return reply(issue());
  if (url.pathname === "/api/issues") {
   const row = issue(), active = row.view === "in-progress";
   if (url.searchParams.get("agent") === "review") {
    const remaining = 10_000 - elapsed;
    const agents = remaining > 0 ? {count:2,next_expiry_s:remaining/1000} : {count:Number(active),next_expiry_s:row.lock?.seconds_left};
    row.agents = {rows:[{agent:"reviewer"}]};
    const issues = remaining > 0 ? [row] : [];
    return reply({issues, counts:{views:{"in-progress":issues.length}}, agents, total:issues.length});
   }
   const issues = location.pathname === "/status" ? [{id:78}] : !active && url.searchParams.get("view") === "in-progress" ? [] : [row];
   const agents = active ? {count:1,next_expiry_s:(claimEnd - start - elapsed)/1000} : {count:0};
   return reply({issues, counts:{views:{open:1,"in-progress":Number(active),idle:Number(!active)}}, agents, total:1});
  }
  if (url.pathname === "/api/runs") return reply({runs:[], total:Number(day && elapsed < 40_000), counts:{today:Number(day && elapsed < 40_000),views:{"passed-today":0, "failed-today":Number(day && elapsed < 40_000)}}});
  if (url.pathname === "/api/runs/22222222" && query.has("hold")) return Promise.resolve(baseFetch(input, options)).then(async response => {
   const run = await response.json();
   holdStep = run.steps[0].plan_path || run.steps[0].name;
   run.held = true; run.status = "running"; run.steps[0].status = "held"; run.steps[0].display_reason = "held for a fix";
   return Response.json(run);
  });
  if (url.pathname === "/mcp" && query.has("hold")) {
   const request = JSON.parse(options.body), call = request.params.name;
   if (call === "run_hold_list") {
    // At the deadline the held time outgrows the narrow header, so the refit moves the focused Raw control.
    const holds = elapsed < 40_000 ? [{step:holdStep, actionable:true, held_since:new Date(start - 30_000).toISOString(), end:new Date(start + 40_000).toISOString(), remaining_seconds:40 - elapsed/1000}] : [];
    reads.push(call);
    return Promise.resolve(Response.json({result:{structuredContent:{holds}}}));
   }
  }
  return baseFetch(input, options);
 };
`;

async function agentFilterExpiry(client) {
 await client.loaded('/issues?q=is:in-progress+agent:review', '.issue-agents');
 const result = await client.evaluate(`(async () => {
  await screen.reading;
  const fixture = expiryFixture, before = fixture.reads.length;
  const input = document.querySelector(".qbox input");
  input.focus();
  await fixture.tick(9_999);
  const early = fixture.reads.length - before;
  await fixture.tick(1);
  return {early, reads:fixture.reads.length-before, rows:document.querySelectorAll(".issues-table .row").length,
   count:document.querySelector(".tab[aria-current=page] .cnt").textContent, focus:document.activeElement===input};
 })()`);
 check(!result.early && result.reads === 1 && !result.rows && result.count === "0" && result.focus,
  'agent filter follows the booking expiry before the claim ends ' + JSON.stringify(result));
}

export async function factExpiry(client) {
 const injection = await client.cdp('Page.addScriptToEvaluateOnNewDocument', {source:fixture});
 const results = [];
 try {
  for (const [width, skew] of [[1280, 1], [390, -1]]) {
   await client.cdp('Emulation.setDeviceMetricsOverride', {width, height:900, deviceScaleFactor:1, mobile:false});
   for (const [path, ready, control, expected] of [
    ['/issues?q=is:open', '.issues-table .row', '.qbox input', 'Idle'],
    ['/issues/77', '.issue-head', '.ltab', 'Idle'],
    ['/status', '.server-facts .page-fact', '[data-key="issues"]', '0 agents online']
   ]) {
    const join = path.includes('?') ? '&' : '?';
    await client.loaded(path + join + 'skew=' + skew, ready);
    const result = await client.evaluate(`(async () => {
     await screen.reading;
     const fixture = expiryFixture, before = fixture.reads.length;
     const control = document.querySelector(${JSON.stringify(control)});
     control.focus({preventScroll:true});
     const details = h("details", {open:""}, h("summary", {}, "Example"));
     if (location.pathname === "/status") document.querySelector(".server-facts").append(details);
     const holder = document.querySelector(".holder-age"), old = holder?.textContent;
     await fixture.tick(30_000);
     const early = fixture.reads.length - before, countdown = holder ? [old, holder.textContent] : null;
     if (${width} === 390) Object.defineProperty(document,"hidden",{configurable:true,value:true});
     await fixture.tick(${width} === 390 ? 30_000 : 10_500);
     const hidden = fixture.reads.length - before;
     if (${width} === 390) await fixture.becameVisible();
     const found = main.textContent.includes(${JSON.stringify(expected)});
     const focus = document.activeElement === control, reads = fixture.reads.length - before;
     for (let i = 0; i < 120; i++) await fixture.tick(30_000);
     return {early, hidden, found, focus, reads, quiet:fixture.reads.length-before-reads, countdown, open:!details.isConnected || details.open};
    })()`);
    check(result.early === 0 && result.hidden === (width === 390 ? 0 : 1) && result.found &&
     // A page that becomes visible is read once whole; on Status that reads agents and the daily run facts.
     result.focus && result.reads === (width === 390 && path === '/status' ? 2 : 1) && result.quiet === 0 && result.open,
     'one claim expiry read preserves the current controls ' + JSON.stringify({path,width,result}));
    if (result.countdown) check(result.countdown[0] !== result.countdown[1] || result.countdown[1].includes('1m left'), 'holder countdown disappeared');
    results.push({path,width,...result});
   }
  }
  await agentFilterExpiry(client);
  await client.loaded('/issues?q=is:in-progress', '.lease');
  const countdown = await client.evaluate(`(async () => {
   await screen.reading;
   const node = document.querySelector(".lease"), row = node.closest(".row"), before = expiryFixture.reads.length;
   await expiryFixture.tick(30_000);
   return {text:node.textContent, same:node.closest(".row")===row, reads:expiryFixture.reads.length-before};
  })()`);
  check(countdown.text === '10s left' && countdown.same && countdown.reads === 0, 'countdown did not use the page clock ' + JSON.stringify(countdown));

  await client.loaded('/issues/77?unclaimed=1', '.issue-head');
  const events = await client.evaluate(`(async () => {
   await screen.reading;
   const fixture = expiryFixture, before = fixture.reads.length;
   for (const [kind,id,claim] of [["issue.leased",99,false],["issue.leased",77,true],["issue.updated",77,true]]) {
    await fixture.emit(kind,id,claim);
    await screen.reading;
   }
   return {reads:fixture.reads.length-before, claimed:main.textContent.includes("In progress")};
  })()`);
  check(events.reads === 2 && events.claimed, 'unlinked issue did not follow only its issue events ' + JSON.stringify(events));
  await client.loaded('/status?midnight=1', '.server-facts .page-fact');
  const midnight = await client.evaluate(`(async () => {
   await screen.reading;
   const fixture = expiryFixture, before = fixture.reads.length;
   const link = document.querySelector('[data-key="runs"]');
   link.focus({preventScroll:true});
   const old = link.textContent;
   await fixture.tick(30_000);
   const early = fixture.reads.length - before;
   await fixture.tick(30_000);
   return {old, next:link.textContent, early, reads:fixture.reads.slice(before), focus:document.activeElement===link};
  })()`);
  check(midnight.old === '1 failed' && midnight.next === '0 failed' && midnight.early === 0 && midnight.focus &&
   midnight.reads.length === 1 && midnight.reads.every(path => path === '/api/runs'),
   'midnight reads only the runs of today and preserves focus ' + JSON.stringify(midnight));

  await client.loaded('/runs?q=is:failed-today&midnight=1', '.runs-table .foot');
  const runsAtMidnight = await client.evaluate(`(async () => {
   await screen.reading;
   const fixture = expiryFixture, before = fixture.reads.length;
   const failed = [...document.querySelectorAll(".tabs .tab")].find(tab => tab.textContent.includes("Failed today"));
   const old = failed.querySelector(".cnt").textContent;
   await fixture.tick(60_000);
   return {old, next:failed.querySelector(".cnt").textContent, reads:fixture.reads.slice(before)};
  })()`);
  check(runsAtMidnight.old === '1' && runsAtMidnight.next === '0' && runsAtMidnight.reads.length === 1,
   'runs list forgets yesterday with one read ' + JSON.stringify(runsAtMidnight));

  await client.loaded('/runs/22222222?hold=1', '.hold-timeline');
  const hold = await client.evaluate(`(async () => {
   await screen.reading;
   const fixture = expiryFixture, before = fixture.reads.length;
   const held = () => [Boolean(document.querySelector(".hold-release")), Boolean(document.querySelector(".hold-timeline")?.textContent.includes("closes by itself"))];
   const old = held();
   document.querySelector('.loghead [data-key="raw"]').focus();
   await fixture.tick(30_000);
   const during = held();
   await fixture.tick(30_000);
   const after = held();
   await fixture.tick(60_000);
   return {old, during, after, focus:document.activeElement?.dataset.key, reads:fixture.reads.slice(before)};
  })()`);
  check(hold.old.every(Boolean) && hold.during.every(Boolean) && !hold.after.some(Boolean) &&
   hold.focus === 'raw' && hold.reads.length === 1 && hold.reads[0] === 'run_hold_list', 'hold deadline rereads holds once ' + JSON.stringify(hold));
  return {results, countdown, events, midnight, runsAtMidnight, hold};
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument', {identifier:injection.identifier});
  await client.cdp('Emulation.clearDeviceMetricsOverride');
 }
}
