import assert from 'node:assert/strict';
import {writeFile} from 'node:fs/promises';
import {step} from './cdp.mjs';
import {pressWebKey, waitForWebPage} from './web-protection-fixture.mjs';

export async function upstreamRow(client) {
 const read = expression => client.evaluate(expression);
 const menu = 'document.querySelector("#upstream-options")';
 const toggle = 'document.querySelector("#upstream-toggle")';
 const input = `${menu}.querySelector('input[data-key="mirror"]')`;
 const row = `${input}.parentElement`;
 const point = async (target, edge = false) => read(`(() => {
  const box = (${target}).getBoundingClientRect();
  return {x: box.x + ${edge ? 'box.width - 3' : 'box.width / 2'}, y: box.y + box.height / 2};
 })()`);
 const click = async target => {
  const at = await point(target);
  for (const type of ['mousePressed', 'mouseReleased']) {
   await client.cdp('Input.dispatchMouseEvent', {type, ...at, button: 'left', clickCount: 1});
  }
 };
 const settled = () => read('screen.reading');
 const checked = async expected => {
  await settled();
  assert.equal(await read(`${input}.checked`), expected, 'row must toggle exactly once');
  assert.equal(await read(`${menu}.hidden`), false, 'row activation must keep the picker open');
  assert.equal(await read('localStorage.getItem("oberth.upstreams")'), expected ? null : '["empty","origin"]',
   'row activation must store the same scope as the checkbox');
  assert.equal(await read(`${row}.querySelector('.num').textContent`), '1', 'row count must stay unchanged');
  assert.equal(await read('document.querySelector("#upstream-count").textContent'), expected ? '3' : '2');
 };

 for (const width of [1480, 1280, 390]) for (const mode of ['light', 'dark']) {
  step('upstream row pointer and keyboard at ' + width + ' in ' + mode);
  await client.cdp('Emulation.setDeviceMetricsOverride', {width, height: 900, deviceScaleFactor: 1, mobile: false});
  await client.loaded('/repos?q=is:all', '.repos-table .row');
  await waitForWebPage(client, 'upstream row loaded', `${input} && !screen.reading`);
  await read(`theme(${JSON.stringify(mode)});document.fonts.ready`);
  await click(toggle);
  await click(`${menu}.querySelector('[data-key="All"]')`);
  await click(`${row}.querySelector('.ell')`);
  await checked(false);
  await click(`${row}.querySelector('.num')`);
  await checked(true);
  await click(input);
  await checked(false);
  const padding = await point(row, true);
  for (const type of ['mousePressed', 'mouseReleased']) {
   await client.cdp('Input.dispatchMouseEvent', {type, ...padding, button: 'left', clickCount: 1});
  }
  await checked(true);
  const gap = await read(`(() => {
   const box = ${row}.querySelector('.ell').getBoundingClientRect();
   return {x: box.x - 4, y: box.y + box.height / 2};
  })()`);
  for (const type of ['mousePressed', 'mouseReleased']) {
   await client.cdp('Input.dispatchMouseEvent', {type, ...gap, button: 'left', clickCount: 1});
  }
  await checked(false);
  await click(`${menu}.querySelector('[data-key="All"]')`);

  if (width === 390) {
   let expected = false;
   for (const at of [await point(`${row}.querySelector('.ell')`), await point(`${row}.querySelector('.num')`),
    await point(input), gap, padding]) {
    await client.cdp('Input.dispatchTouchEvent', {type: 'touchStart', touchPoints: [{...at, radiusX: 1, radiusY: 1}]});
    await client.cdp('Input.dispatchTouchEvent', {type: 'touchEnd', touchPoints: []});
    await checked(expected);
    expected = !expected;
   }
   await click(`${menu}.querySelector('[data-key="All"]')`);
  }

  await client.cdp('Input.dispatchMouseEvent', {type: 'mouseMoved', x: 0, y: 0});
  const bounds = await read(`(() => {
   const label = ${row}, box = label.getBoundingClientRect();
   return {tag: label.tagName, inputs: label.querySelectorAll('input').length,
    height: box.height, background: getComputedStyle(label).backgroundColor,
    pointer: [label, ...label.children].every(node => getComputedStyle(node).cursor === 'pointer'),
    lines: [...label.querySelectorAll('span')].every(node => {
     const bounds = node.getBoundingClientRect();
     return bounds.top >= box.top && bounds.bottom <= box.bottom && node.scrollHeight <= bounds.height;
    })};
  })()`);
  assert.equal(bounds.tag, 'LABEL');
  assert.equal(bounds.inputs, 1);
  assert.ok(bounds.height >= 32 && bounds.lines, 'one-line row must have a 32px hit area');
  assert.ok(bounds.pointer, 'the entire row, including the checkbox, must show a pointer');
  await client.cdp('Input.dispatchMouseEvent', {type: 'mouseMoved', ...await point(row)});
  assert.notEqual(await read(`getComputedStyle(${row}).backgroundColor`), bounds.background, 'row must show hover feedback');
  const {nodes} = await client.cdp('Accessibility.getFullAXTree');
  const picker = nodes.find(node => node.role?.value === 'group' && node.name?.value === 'Upstreams');
  assert.ok(picker, 'upstream picker must be an accessible group');
  const within = node => node && (node === picker || within(nodes.find(parent => parent.nodeId === node.parentId)));
  assert.deepEqual(nodes.filter(node => node.role?.value === 'checkbox' && within(node)).map(node => node.name.value).sort(),
   ['empty 0', 'mirror 1', 'origin 2'],
   'each row must expose one checkbox labelled by its upstream name');
  const capture = await client.cdp('Page.captureScreenshot', {format: 'png'});
  await writeFile(client.artifacts + '/upstream-row-' + width + '-' + mode + '.png', Buffer.from(capture.data, 'base64'));

  await read(`${menu}.querySelector('[data-key="None"]').focus()`);
  for (const name of ['empty', 'mirror', 'origin']) {
   await pressWebKey(client, 'Tab');
   assert.equal(await read('document.activeElement.dataset.key'), name, 'Tab must reach each checkbox once');
   await pressWebKey(client, ' ', 'Space');
   await settled();
   assert.equal(await read(`document.activeElement.checked`), false);
  }
  await pressWebKey(client, 'Tab');
  assert.equal(await read(`${menu}.hidden`), true, 'Tab outside must close the picker');
  await click(toggle);
  await pressWebKey(client, 'Escape');
  assert.equal(await read(`${menu}.hidden && document.activeElement === ${toggle}`), true);
  await click(toggle);
  await click(`${menu}.querySelector('[data-key="All"]')`);
 }
 await read('theme("dark")');
 await client.cdp('Emulation.clearDeviceMetricsOverride');
 return 'mouse and touch on name, count, checkbox, gap and padding; hover, accessibility and keyboard';
}
