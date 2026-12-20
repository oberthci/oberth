import {deadline} from './cdp.mjs';

export const waitForWebPage = (client, label, condition) => deadline(label, () => client.evaluate(`new Promise(resolve => {
 const ready = () => ${condition} ? resolve() : requestAnimationFrame(ready);
 ready();
})`));

// Let each test deliver one live event after the page subscribes. Other reads
// go to the example server unless the test installs a response control.
export function observeWebPage(client) {
 return client.cdp('Page.addScriptToEvaluateOnNewDocument', {source: `{
 const native = window.fetch;
 window.webEvents = {cursor: 0, emit(kind) {
  if (!this.send) throw new Error('page has no pending event subscription');
  const id = ++this.cursor;
  this.send({events: [{id, kind}], next_after_id: id});
  return id;
 }};
 window.fetch = (path, options = {}) => {
  if (new URL(path, location.href).pathname !== '/api/events/wait') return native(path, options);
  return new Promise((resolve, reject) => {
   const signal = options.signal;
   if (signal.aborted) { reject(signal.reason); return; }
   const abort = () => { webEvents.send = null; reject(signal.reason); };
   webEvents.send = value => {
    webEvents.send = null;
    signal.removeEventListener('abort', abort);
    resolve(new Response(JSON.stringify(value), {headers: {'Content-Type': 'application/json'}}));
   };
   signal.addEventListener('abort', abort, {once: true});
  });
 };
}`});
}
