import assert from 'node:assert/strict';
import {step} from './cdp.mjs';

export async function renderedStatusExplanation(client) {
 step('issue status chip exposes its explanation');
 for (const [id,label,explanation] of [[71,'In progress',/In progress/],[70,'Idle',/started, then left/i]]) {
  await client.loaded('/issues/' + id, '.issue-head');
  const name = await client.evaluate(`(() => {
   const row = Array.from(document.querySelectorAll('.page-fact')).find(item => item.firstChild.textContent === 'Status');
   const chip = row?.querySelector('.state');
   return {label: chip?.textContent.trim(), explanation: chip?.title};
  })()`);
  assert.equal(name.label, label, 'issue detail uses the list state wording');
  assert.match(name.explanation, explanation, 'issue status chip needs an explanation');
 }
}

export async function renderedTextContrast(client, context) {
 const facts = await client.evaluate(`(() => {
  const canvas = document.createElement('canvas');
  canvas.width = canvas.height = 1;
  const paint = canvas.getContext('2d', {willReadFrequently: true});
  const colours = new Map(), backgrounds = new Map();
  function rgba(value) {
   if (!colours.has(value)) {
    paint.clearRect(0, 0, 1, 1);
    paint.fillStyle = value;
    paint.fillRect(0, 0, 1, 1);
    const colour = [...paint.getImageData(0, 0, 1, 1).data];
    colour[3] /= 255;
    colours.set(value, colour);
   }
   return colours.get(value);
  }
  const over = (colour, background) => background.map((channel, i) => colour[i] * colour[3] + channel * (1 - colour[3]));
  function background(node) {
   if (!node) return [255, 255, 255];
   if (!backgrounds.has(node)) backgrounds.set(node, over(rgba(getComputedStyle(node).backgroundColor), background(node.parentElement)));
   return backgrounds.get(node);
  }
  const luminance = colour => colour.reduce((sum, channel, i) => {
   const value = channel / 255;
   return sum + (value <= .04045 ? value / 12.92 : ((value + .055) / 1.055) ** 2.4) * [.2126, .7152, .0722][i];
  }, 0);
  const failures = [];
  let count = 0;
  for (const node of document.querySelectorAll('body *')) {
   if (!node.checkVisibility({opacityProperty: true, visibilityProperty: true}) || node.closest('[aria-hidden=true]')) continue;
   const ownText = [...node.childNodes].filter(child => child.nodeType === Node.TEXT_NODE).map(child => child.textContent).join('').trim();
   const control = node.matches('input[type=text],input[type=password],select');
   if (!ownText && !control) continue;
   const style = getComputedStyle(node, control && !node.value && node.placeholder ? '::placeholder' : null);
   const ink = [...rgba(style.color)], surface = background(node);
   for (let parent = node; parent; parent = parent.parentElement) ink[3] *= Number(getComputedStyle(parent).opacity);
   const a = luminance(over(ink, surface)), b = luminance(surface);
   const ratio = (Math.max(a, b) + .05) / (Math.min(a, b) + .05);
   count++;
   if (ratio < 4.5) failures.push({sample: (ownText || node.placeholder || node.value || '').slice(0, 50),
    selector: node.tagName.toLowerCase() + '.' + node.className, ratio: Number(ratio.toFixed(2))});
  }
  return {count, failures};
 })()`);
 assert.ok(facts.count > 0, 'no rendered text checked on ' + context);
 assert.deepEqual(facts.failures, [], 'rendered text contrast on ' + context);
}
