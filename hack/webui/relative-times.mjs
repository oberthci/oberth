import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {workspaceFixture, workspaceInjection} from './workspace-fixture.mjs';

export async function relativeTimes(client) {
 const results = [];
 const fixture = workspaceFixture();
 fixture.issues[0].activity[0].time = '2026-11-16T20:21:20Z';
 const injection = await client.cdp('Page.addScriptToEvaluateOnNewDocument', {source: workspaceInjection(fixture)});
 try {
  for (const width of [1440, 1340, 1100, 400]) {
   await client.cdp('Emulation.setDeviceMetricsOverride', {width, height: 1000, deviceScaleFactor: 1, mobile: false});
   for (const [page, path, selector] of [['runs', '/runs?view=all', '.runs a.row'],
    ['run', '/runs/22222222', '.run-fact time'], ['issues', '/issues?view=all', '.issues a.row'],
    ['stuck', '/issues?view=stuck', '.issues a.row'], ['activity', '/issues/12154', '.issue-activity time']]) {
    await client.loaded(path, selector);
    for (const theme of ['dark', 'light']) {
     const metrics = await client.evaluate(`(() => {
      document.documentElement.dataset.theme = ${JSON.stringify(theme)};
      const times = [...document.querySelectorAll('main time[datetime]')];
      const rows = [...document.querySelectorAll('.runs a.row, .issues a.row, .issue-activity .row:not(.head), .run-fact')].filter(row => row.checkVisibility());
      const whole = node => {const range = document.createRange(); range.selectNodeContents(node); const box = node.getBoundingClientRect(); return range.getBoundingClientRect().width <= box.width + .5;};
      return {overflow: document.documentElement.scrollWidth > innerWidth,
       times: times.map(node => ({text: node.textContent, at: node.dateTime, title: node.title, whole: !node.checkVisibility() || whole(node)})),
       heights: rows.map(row => row.getBoundingClientRect().height),
       when: [...document.querySelectorAll('.runs .when time')].map(node => ({text: node.textContent, title: node.title, visible: node.checkVisibility()}))};
     })()`);
     const context = JSON.stringify({width, theme, page, metrics});
     check(metrics.times.length > 0 && metrics.times.every(t => /ago$|^just now$/.test(t.text) && /GMT\+0100/.test(t.title)), 'relative age or viewer-zone hover missing ' + context);
     check(!metrics.overflow && metrics.heights.every(height => height === 37) && metrics.times.every(t => t.whole), 'relative timestamp wraps or clips a row ' + context);
     if (page === 'runs') check((width < 1400 || metrics.when.every(t => t.visible)) && metrics.when.length > 0 && metrics.when.every(t => /ago$/.test(t.text) && /GMT\+0100/.test(t.title)), 'Runs When column missing relative age ' + context);
     if (page === 'runs' || page === 'activity') {
      const shot = await client.cdp('Page.captureScreenshot', {format: 'png'});
      await writeFile(`${client.artifacts}/relative-${page}-${width}-${theme}.png`, Buffer.from(shot.data, 'base64'));
     }
     results.push({width, theme, page, ...metrics});
    }
   }
  }
  const mcpTick = await client.evaluate(`(() => {
   const node = document.querySelector('.issue-activity time'), row = node.closest('.row'), before = Date.now, reads = uiFetches.length;
   const initial = {age: node.textContent, what: row.querySelector('.activity-name').textContent};
   try {Date.now = () => before() + 30000; refreshTimes(); return {initial, age: node.textContent, text: row.textContent, what: row.querySelector('.activity-name').title, sameRow: row === node.closest('.row'), newReads: uiFetches.length - reads};} finally {Date.now = before;}
  })()`);
  check(mcpTick.initial.age === 'just now' && mcpTick.initial.what === 'last call' && mcpTick.age === '1m ago' && mcpTick.what === 'last call' && !mcpTick.text.includes('40s ago') && mcpTick.text.includes('8 calls') && mcpTick.sameRow && mcpTick.newReads === 0, 'MCP activity kept a second server age ' + JSON.stringify(mcpTick));
  // Tick production code with a fake browser clock; no network read or row replacement is involved.
  const tick = await client.evaluate(`(() => {
   const node = document.querySelector('.issue-activity time'), row = node.closest('.row'), at = Date.parse(node.dateTime);
   const before = Date.now; try {Date.now = () => at + 7500000; refreshTimes(); return {text: node.textContent, sameRow: row === node.closest('.row'), title: node.title};} finally {Date.now = before;}
  })()`);
  check(tick.text === '2h 5m ago' && tick.sameRow && /GMT\+0100/.test(tick.title), 'browser tick did not update existing timestamp ' + JSON.stringify(tick));
  return {results, tick, mcpTick};
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument', {identifier: injection.identifier});}
}
