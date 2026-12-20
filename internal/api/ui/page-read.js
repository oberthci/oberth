"use strict";
const initialReadTimeout = 30_000;
const loadingText = "Loading\u2026";
function loadingAfter(show, signal) {
 const timer = setTimeout(show, 300);
 const stop = () => { clearTimeout(timer); signal.removeEventListener("abort", stop); };
 signal.addEventListener("abort", stop, {once: true});
 return stop;
}
const loadTimedOut = error => error.name === "TimeoutError" || error.status === 504 || error.reason === "Observation timed out.";
function showInitialTimeout(view) {
 view.initialTimedOut = true;
 view.readController?.abort(); view.controller.abort(); view.logs?.abort();
 notice.replaceChildren(h("p", {}, copy.initialTimeout[0], " ", button("Try again", () => location.reload())));
}
async function readPage(view, signal, read = view.read) {
 if (view.readSucceeded) return read();
 const attempt = AbortSignal.any([signal, AbortSignal.timeout(initialReadTimeout)]);
 let stop;
 const ended = new Promise((_, reject) => {
  stop = () => reject(attempt.reason);
  attempt.addEventListener("abort", stop, {once: true});
 });
 try { return await Promise.race([read(), ended]); }
 finally { attempt.removeEventListener("abort", stop); }
}
function setPageExpiry(view, fact, at, read) {
 view.expiries ||= new Map();
 if (Number.isFinite(at)) view.expiries.set(fact, {at, read});
 else view.expiries.delete(fact);
}
function refreshExpired(view) {
 if (document.hidden || view?.controller.signal.aborted || view?.reading || view?.filterPending || !view?.expiries?.size) return;
 const now = performance.now(), reads = [];
 for (const [fact, {at, read}] of view.expiries) {
  if (at > now) continue;
  view.expiries.delete(fact);
  reads.push(read);
 }
 if (reads.length) return refresh(view, false, false, reads.every(Boolean) ? () => Promise.all(reads.map(read => read())) : undefined);
}
function refresh(view, spaced = false, reuseList = false, read) {
 if (view.controller.signal.aborted) return Promise.resolve(false);
 if (!reuseList) view.invalidateList?.();
 if (view.filterPending) { view.dirty = true; return view.reading || Promise.resolve(); }
 view.dirty = true; view.urgent ||= !spaced;
 view.pendingRead = read;
 if (!spaced) view.readPause?.abort();
 if (!view.reading) {
  const reading = redraw(view, spaced).finally(() => {
   if (view.reading !== reading) return;
   view.reading = null;
   if (view.dirty && !document.hidden && !view.controller.signal.aborted) refresh(view, false, true);
  });
  view.reading = reading;
 }
 return view.reading;
}
async function redraw(view, spaced) {
 const signal = view.controller.signal;
 try {
  while (view.dirty && !signal.aborted) {
   if (signal.aborted || document.hidden) return false;
   const immediate = view.urgent; view.urgent = false; view.dirty = false;
   const read = view.pendingRead; view.pendingRead = undefined;
   const revision = view.revision, reader = view.requery ? new AbortController() : null;
   const stop = () => reader?.abort();
   if (reader) { view.readController = reader; signal.addEventListener("abort", stop, {once: true}); }
   try { await readPage(view, reader?.signal || signal, read); }
   catch (error) { if (revision === view.revision) throw error; }
   finally { signal.removeEventListener("abort", stop); updateReloadLinks(); }
   if (revision !== view.revision) return false;
   view.search = location.search;

   view.readSucceeded = true;
   view.readError?.remove(); view.liveError?.remove();
   if (spaced && !immediate && !view.urgent) {
    const pause = view.readPause = new AbortController(), stop = () => pause.abort();
    signal.addEventListener("abort", stop, {once: true});
    if (signal.aborted) stop();
    try { await waitRetry(readSpacing, pause.signal); }
    finally { signal.removeEventListener("abort", stop); view.readPause = null; }
   }
  }
  if (view.actionAccepted && !signal.aborted) releaseActions(view);
  return !signal.aborted;
 } catch (error) {
  // Connection trouble shows only the Reconnecting notice (first read); a server that answered shows its read error.
  if (!signal.aborted) {
   if (!view.readSucceeded && loadTimedOut(error)) showInitialTimeout(view);
   else if (view.readFailure?.(error)) return false;
   else if (!trouble(error) && !connection.notice?.isConnected) view.readError = showError(error);
   else if (!view.readSucceeded) reconnecting();
  }
  return false;
 }
}
