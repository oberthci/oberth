import assert from 'node:assert/strict';
import {step} from './cdp.mjs';
import {pressWebKey, waitForWebPage} from './web-protection-fixture.mjs';

const runPath = '/runs/22222222';
const pager = '.steps [aria-label="Step pages"]';
const firstStep = '.steps a.row';

export async function pagesDesign(client) {
 const injection = await client.cdp('Page.addScriptToEvaluateOnNewDocument', {source: `{
  const nativeFetch = window.fetch;
  window.fetch = async (path, options) => {
   const response = await nativeFetch(path, options);
   const url = new URL(path, location.href);
   if (url.pathname !== '/api${runPath}' || url.searchParams.get('view') !== 'full') return response;
   const run = await response.json();
   const offset = Number(url.searchParams.get('step_offset') || 0), limit = Number(url.searchParams.get('step_limit'));
   const total = 105, length = Math.min(total - offset, limit), template = run.steps[0] || {};
   const steps = Array.from({length}, (_, index) => ({...template, plan_path: 'plan-' + (offset + index),
    name: 'Step ' + (offset + index), status: 'passed'}));
   Object.assign(run, {status: 'passed', held: false, failed: 0, passed: total, step_count: total, steps_planned_exact: true, steps});
   if (offset + length < total) run.next_step_offset = offset + length;
   else delete run.next_step_offset;
   return Response.json(run);
  };
 }`});
 const page = offset => waitForWebPage(client, 'step page at ' + offset,
  `document.querySelector('${firstStep}')?.dataset.key === 'plan-${offset}' && !screen.reading`);
 const click = async key => {
  const {x, y} = await client.evaluate(`(() => {
   const link = document.querySelector('${pager} a[aria-keyshortcuts="${key}"]');
   link.scrollIntoView({block: 'center'});
   const rect = link.getBoundingClientRect();
   return {x: rect.x + rect.width / 2, y: rect.y + rect.height / 2};
  })()`);
  for (const type of ['mousePressed', 'mouseReleased']) {
   await client.cdp('Input.dispatchMouseEvent', {type, x, y, button: 'left', clickCount: 1});
  }
 };
 try {
  step('run step pager supports mouse, keys and reload');
  await client.loaded(runPath, firstStep);
  await page(0);
  await click('ArrowRight');
  await page(100);
  await click('ArrowLeft');
  await page(0);
  await pressWebKey(client, 'ArrowRight');
  await page(100);
  await pressWebKey(client, 'ArrowLeft');
  await page(0);
  await pressWebKey(client, 'ArrowRight');
  await page(100);
  assert.equal(await client.evaluate(`document.querySelector('${pager} .position').textContent`), 'Steps 101-105 of 105');
  const search = await client.evaluate('location.search');
  assert.equal(new URLSearchParams(search).get('step_offset'), '100');
  await client.loaded(runPath + search, firstStep);
  await page(100);
  return {stepOffset: 100};
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument', {identifier: injection.identifier});
 }
}

export async function runDurationProtection(client) {
 step('running duration follows the clock');
 const injection = await client.cdp('Page.addScriptToEvaluateOnNewDocument', {source: `{
  const native = window.setTimeout;
  window.setTimeout = (callback, delay, ...args) => {
   if (callback.name === "refreshTimes") window.tickRunDuration = () => callback(...args);
   return native(callback, delay, ...args);
  };
 }`});
 try {
  await client.loaded('/runs/33333333', '.run-duration [data-start]');
  const clock = await client.evaluate(`(() => {
   const cell = document.querySelector('.run-duration [data-start]');
   const before = cell.textContent, clockNow = Date.now, later = clockNow() + 60000;
   Date.now = () => later;
   try { tickRunDuration(); } finally { Date.now = clockNow; }
   return {before, after: cell.textContent};
  })()`);
  assert.notEqual(clock.after, clock.before, 'running duration did not advance after one minute');
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument', {identifier: injection.identifier});
 }
}

export async function runHoldResultProtection(client) {
 step('step header shows the recorded hold outcome');
 const injection = await client.cdp('Page.addScriptToEvaluateOnNewDocument', {source: `{
  const native = window.fetch;
  window.fetch = async (path, options) => {
   const response = await native(path, options);
   if (new URL(path, location.href).pathname !== '/api/runs/a0000000000000000000000000000009') return response;
   const run = await response.json();
   const patched = run.steps.find(item => item.plan_path === 'p2');
   if (patched) patched.assist_detail = 'patched and resumed, passed';
   return Response.json(run);
  };
 }`});
 try {
  await client.loaded('/runs/a0000000000000000000000000000009', firstStep);
  await client.evaluate(`document.querySelector('.steps [data-key=p2]').click()`);
  assert.match(await client.evaluate(`document.querySelector('.loghead .step-reason')?.innerText || ''`),
   /patched and resumed, passed/, 'selected step header dropped the recorded hold result');
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument', {identifier: injection.identifier});
 }
}
