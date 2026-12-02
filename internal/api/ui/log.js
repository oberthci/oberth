"use strict";
// Step log reading and the live log tail; they use the shared helpers of app.js, which loads after this file.
async function loadLog(view, path, args, regions, restart) {
 if (restart) { view.logs.abort(); view.logs = new AbortController(); regions.streamSource = null; }
 const signal = view.logs.signal;
 let delay = 250, observedStep, observedContent;
 view.logBusy = true; view.logDirty = false; view.logReload = () => loadLog(view, path, args, regions, false);
 try {
  while (!signal.aborted) {
   if (document.hidden) await visibleLog(signal);
   if (signal.aborted) return;
   try {
    const step = view.logStep;
    if (args.step !== undefined && step?.status === "queued" && !step.attempts?.length && !step.logs?.length) return;
    const native = args.node_id !== undefined;
    const result = await get(path + (native ? "/containerlog?" : "/logs?") + params({tail: true, limit: 500, ...args}), signal);
    if (signal.aborted) return;
    const target = native ? args : result.containers?.at(-1);
    const following = result.meta.follow && args.byte_offset === undefined && target;
    if (following) {
     const source = JSON.stringify([path, target.node_id, target.container]);
     if (regions.streamSource !== source) { resetLog(regions, ""); regions.streamBytes = 0; regions.streamSource = source; }
    } else if (!(regions.streamSource && !result.content && (result.meta.copying || result.meta.waiting))) {
     const content = result.content || "", shown = regions.output.textContent;
     if (content !== shown && content.startsWith(shown)) appendLive(regions, content.slice(shown.length));
     else if (content !== shown) resetLog(regions, content);
     regions.streamSource = null;
    }
    const open = regions.status.querySelector("details")?.open;
    const status = [...(result.containers || []).map(item => h("p", {}, "Container: " + item.container)), h("p", {}, result.display_reason || result.meta.reason || (result.content ? "" : copy.emptyLog[0])), logUsage(result.usage), detail(result.detail || result.meta.detail, open)].filter(Boolean);
    if (regions.status.childNodes.length !== status.length || status.some((node, index) => !node.isEqualNode(regions.status.childNodes[index]))) regions.status.replaceChildren(...status);
    const earlier = regions.controls.querySelector("button");
    if (!result.meta.has_more || earlier?.byteOffset !== result.meta.next_byte_offset) earlier?.remove();
    if (result.meta.has_more && !regions.controls.querySelector("button")) {
     const control = button("Earlier output", () => loadLog(view, path, {...args, byte_offset: result.meta.next_byte_offset}, regions, true));
     control.byteOffset = result.meta.next_byte_offset; regions.controls.append(control);
    }
    const projection = JSON.stringify(view.logStep);
    if (projection !== observedStep || result.content !== observedContent) delay = 250;
    observedStep = projection; observedContent = result.content;
    const waiting = result.meta.waiting && view.runStatus === "running" && view.logStep?.status === "running" && args.byte_offset === undefined;
    if (result.meta.copying || (result.meta.follow && args.byte_offset === undefined && !target)) { delay = 250; await waitRetry(250, signal); continue; }
    if (waiting) { await waitLogRetry(view, delay, signal); delay = Math.min(5000, delay * 2); continue; }
    if (!result.meta.follow || args.byte_offset !== undefined || !target) return;
    await streamLog(path, target, {regions, signal});
    await waitRetry(readSpacing, signal);
   } catch (error) {
    if (signal.aborted) return;
    if (!trouble(error) && !(args.step !== undefined && error.code === "not_found")) showError(error, regions.status);
    await waitRetry(error.retry || 5000, signal);
   }
  }
 } finally {
  if (view.logs.signal === signal) {
   view.logBusy = false;
   if (view.logDirty && !signal.aborted) view.logReload();
  }
 }
}
function logUsage(usage) {
 if (!usage) return null;
 return h("p", {class: "muted"}, "Retained logs: " + usage.body.logical + " body bytes, " + usage.index.logical + " index bytes · " + (usage.body.allocated + usage.index.allocated) + " allocated bytes · physical run " + usage.physical_run_id + (usage.trimmed ? " · log trimmed" : "") + (usage.capture_limited ? " · " + usage.capture_reason : "") + (usage.incomplete ? " · capture incomplete" : "") + (usage.accounting_complete ? "" : " · accounting incomplete") + (usage.purge_completed ? " · purged" : usage.purge_pending ? " · purge pending" : "") + " · " + usage.protection_reason);
}
async function visibleLog(signal) {
 if (!document.hidden || signal.aborted) return;
 await new Promise(resolve => {
  const ready = () => {
   if (document.hidden && !signal.aborted) return;
   document.removeEventListener("visibilitychange", ready); signal.removeEventListener("abort", ready); resolve();
  };
  document.addEventListener("visibilitychange", ready); signal.addEventListener("abort", ready, {once: true}); ready();
 });
}
async function waitLogRetry(view, milliseconds, signal) {
 const timer = new AbortController(), wake = () => timer.abort();
 const visible = () => { if (!document.hidden) wake(); };
 view.logWake = wake;
 signal.addEventListener("abort", wake, {once: true}); document.addEventListener("visibilitychange", visible);
 try { if (signal.aborted) wake(); await waitRetry(milliseconds, timer.signal); }
 finally {
  signal.removeEventListener("abort", wake); document.removeEventListener("visibilitychange", visible);
  if (view.logWake === wake) view.logWake = null;
 }
}
async function streamLog(path, target, context) {
 const {regions, signal} = context;
 const response = await exchange(path + "/containerlog/stream?" + params({node_id: target.node_id, container: target.container}), {signal});
 const reader = response.body.getReader(), decoder = new TextDecoder();
 let received = 0;
 try {
  while (!signal.aborted) {
   const part = await reader.read();
   const bytes = part.value || new Uint8Array(), skip = Math.min(bytes.length, Math.max(0, (regions.streamBytes || 0) - received));
   received += bytes.length;
   regions.streamBytes = Math.max(regions.streamBytes || 0, received);
   appendLive(regions, decoder.decode(bytes.subarray(skip), {stream: !part.done}));
   if (part.done) break;
  }
 } finally { await reader.cancel().catch(() => {}); reader.releaseLock(); }
}
function resetLog(regions, text) {
 if (regions.liveBytes !== undefined && regions.output.textContent === text) return;
 const next = {output: document.createElement("pre"), status: regions.status, liveBytes: 0, lines: 0, open: false};
 appendLive(next, text);
 regions.output.replaceChildren(...next.output.childNodes);
 regions.liveBytes = next.liveBytes; regions.lines = next.lines; regions.open = next.open;
 numberLines(regions);
}
function newlines(text) {
 let count = 0;
 for (let index = text.indexOf("\n"); index >= 0; index = text.indexOf("\n", index + 1)) count++;
 return count;
}
// The gutter is one text node of line numbers beside the log; it is never part of the log's text.
function numbersLength(count) {
 let length = 0;
 for (let digits = 1, first = 1; first <= count; digits++, first *= 10) length += (Math.min(count, first * 10 - 1) - first + 1) * (digits + 1);
 return length;
}
function numberLines(regions) {
 const gutter = regions.gutter;
 if (!gutter) return;
 gutter.lines ??= 0;
 const total = regions.lines + (regions.open ? 1 : 0), node = gutter.firstChild;
 if (total < gutter.lines) node.deleteData(numbersLength(total), node.length);
 else if (total > gutter.lines) {
  const numbers = [];
  for (let line = gutter.lines + 1; line <= total; line++) numbers.push(line + "\n");
  node.appendData(numbers.join(""));
 }
 gutter.lines = total;
}
function appendLive(regions, text) {
 if (regions.liveBytes === undefined) { const initial = regions.output.textContent; resetLog(regions, initial); }
 const encoder = new TextEncoder(), decoder = new TextDecoder(), bytes = encoder.encode(text);
 for (let offset = 0; offset < bytes.length;) {
  let tail = regions.output.lastChild;
  if (!tail || tail.logBytes > 4092) { tail = document.createTextNode(""); tail.logBytes = 0; regions.output.append(tail); }
  let end = Math.min(offset + 4096 - tail.logBytes, bytes.length);
  while (end < bytes.length && (bytes[end] & 0xc0) === 0x80) end--;
  tail.appendData(decoder.decode(bytes.subarray(offset, end)));
  tail.logBytes += end - offset; regions.liveBytes += end - offset; offset = end;
 }
 regions.lines = (regions.lines || 0) + newlines(text);
 if (text) regions.open = !text.endsWith("\n");
 if (regions.liveBytes > 1048576) {
  regions.status.replaceChildren(empty(copy.logBound));
  while (regions.liveBytes > 1048576) {
   const head = regions.output.firstChild;
   let cut = regions.liveBytes - 1048576;
   if (cut >= head.logBytes) { regions.liveBytes -= head.logBytes; regions.lines -= newlines(head.data); head.remove(); continue; }
   const bytes = encoder.encode(head.data), before = head.data;
   while (cut < bytes.length && (bytes[cut] & 0xc0) === 0x80) cut++;
   head.data = decoder.decode(bytes.subarray(cut)); head.logBytes -= cut; regions.liveBytes -= cut;
   regions.lines -= newlines(before.slice(0, before.length - head.data.length));
  }
 }
 numberLines(regions);
}
