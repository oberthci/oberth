import {writeFile} from 'node:fs/promises';
import {check, step} from './cdp.mjs';
import {workspaceFixture, workspaceInjection} from './workspace-fixture.mjs';

export async function issueColumns(client) {
 step('issue column alignment and empty cells');
 const fixture = workspaceFixture();
 fixture.issues = fixture.issues.slice(0, 8).map((issue, i) => ({...issue, state: 'open',
  repo: i & 4 ? 'github/team/widget' : '', upstream: 'github',
  lock: i & 2 ? {...issue.lock, host: 'builder', account: i & 1 ? 'dev*@ex*.com' : ''} : null}));
 const injection = await client.cdp('Page.addScriptToEvaluateOnNewDocument', {source: workspaceInjection(fixture)});
 const results = [];
 try {
  for (const width of [1920,1600,1580,1579,1340,1339,920,919,820,819,680,679,520,519,411,410,430,360,320]) {
   await client.cdp('Emulation.setDeviceMetricsOverride', {width,height:1000,deviceScaleFactor:1,mobile:false});
   await client.loaded('/issues?view=all', '.issues a.row');
   for (const theme of ['light','dark','mono','color']) {
    const metrics = await client.evaluate(`(() => {
     theme(${JSON.stringify(theme)});
     const cells = row => [...row.children].map(cell => {
      const style = getComputedStyle(cell), rect = cell.getBoundingClientRect();
      return {text:cell.textContent,classes:cell.className,visible:cell.checkVisibility(),left:rect.left,right:rect.right,
       align:style.textAlign,color:style.color,font:style.font,spacing:style.letterSpacing,space:style.whiteSpace};
     });
     return {header:cells(document.querySelector('.issues .head')), rows:[...document.querySelectorAll('.issues a.row')].map(row => ({cells:cells(row),height:row.getBoundingClientRect().height})),overflow:document.documentElement.scrollWidth>innerWidth};
    })()`);
    const context = JSON.stringify({width,theme,...metrics});
    check(metrics.header.map(cell => cell.text).join('|') === '#|Issue|Repo|Status|Agent|Account|Last activity', 'issue headers wrong ' + context);
    check(metrics.header.every(cell => cell.classes.split(' ')[0] === 'column-heading' && cell.color === metrics.header[0].color && cell.font === metrics.header[0].font && cell.spacing === metrics.header[0].spacing), 'issue header styles differ ' + context);
    check(metrics.rows.length === 8 && metrics.rows.every(row => row.cells.length === metrics.header.length), 'issue cells shifted ' + context);
    check(metrics.rows.every(row => row.height === 37 && row.cells.every(cell => cell.space === 'nowrap')), 'issue rows wrapped ' + context);
    check(!metrics.overflow, 'issue page overflow ' + context);
    for (const row of metrics.rows) {
     // Grouping preserves this fixture's source order within its milestones.
     const id = Number(row.cells[0].text.slice(1)), index = fixture.issues.findIndex(issue => issue.id === id);
     check(row.cells[2].text === (index & 4 ? 'widget' : '—') && row.cells[4].text === (index & 2 ? 'builder' : '—') && row.cells[5].text === ((index & 3) === 3 ? 'dev*@ex*.com' : '—'), 'issue empty value or repo wrong ' + context);
     check(row.cells.every((cell, j) => cell.align === metrics.header[j].align && cell.align === (j === 6 ? 'right' : 'left')), 'issue text alignment differs ' + context);
     if (width >= 680) check(row.cells.every((cell, j) => cell.visible === metrics.header[j].visible && (!cell.visible || Math.abs(cell.left - metrics.header[j].left) < .5 && Math.abs(cell.right - metrics.header[j].right) < .5)), 'issue header/row columns differ ' + context);
     check(row.cells[5].visible === (width >= 1580) && row.cells[2].visible === (width >= 820), 'issue responsive column hiding wrong ' + context);
    }
    results.push({width,theme,rows:metrics.rows.length});
   }
   if ([1600,819,430].includes(width)) {
    const capture = await client.cdp('Page.captureScreenshot', {format:'png'});
    await writeFile(client.artifacts + '/UICOL-' + width + '.png', Buffer.from(capture.data, 'base64'));
   }
  }
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument', {identifier:injection.identifier});
  await client.evaluate(`theme('auto')`);
  await client.cdp('Emulation.setDeviceMetricsOverride', {width:1280,height:900,deviceScaleFactor:1,mobile:false});
 }
 return results;
}
