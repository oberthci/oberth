"use strict";
// Step log reading and the live log tail; they use the shared helpers of app.js, which loads after this file.
async function loadLog(view, path, args, regions, restart) {
 if (restart) { view.logs.abort(); view.logs = new AbortController(); regions.streamSource = null; regions.streamCheckpoint = null; regions.streamReplay = null; }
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
    const result = await get(path + (native ? "/containerlog?" : "/logs?") + params({tail: true, limit: 500, ...args, raw: true}), signal);
    if (signal.aborted) return;
    const target = native ? args : result.containers?.at(-1);
    const following = result.meta.follow && args.byte_offset === undefined && target;
    let snapshot;
    if (following) {
     const source = JSON.stringify([path, target.node_id, target.container]);
     const skip = result.meta.follow_skip_bytes || 0;
     if (regions.streamSource !== source) {
      resetLog(regions, skip || result.meta.assist_lines?.length ? result.content || "" : "");
      regions.streamReplay = null; regions.streamSource = source; regions.streamCheckpoint = null;
     }
     if (skip || result.meta.assist_lines?.length || regions.output.querySelector(".assist-banner")) snapshot = {content: result.content || "", marked: result.meta.assist_lines || [], skip};
    } else {
     const content = result.content || "", shown = regions.output.textContent;
     const keep = regions.streamSource && (result.meta.copying || result.meta.waiting || shown.endsWith(content) || shown.startsWith(content));
     const merged = regions.streamSource && !result.meta.copying && !result.meta.waiting && result.meta.assist_lines?.length && mergeSnapshot(regions, content, result.meta.assist_lines);
     if (!merged && !keep && content !== shown && content.startsWith(shown)) appendLive(regions, content.slice(shown.length));
     else if (!merged && !keep && content !== shown) { resetLog(regions, content); regions.streamSource = null; regions.streamCheckpoint = null; regions.streamReplay = null; }
    }
    const content = result.content || "", shown = regions.output.textContent;
    const markOffset = shown.startsWith(content) ? 0 : shown.lastIndexOf(content);
    if (!following && markOffset >= 0 && (result.meta.assist_lines?.length || regions.output.querySelector(".assist-banner"))) markLog(regions, content, result.meta.assist_lines || [], markOffset);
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
    const waiting = result.meta.waiting && view.runStatus === "running" && ["running", "held"].includes(view.logStep?.status) && args.byte_offset === undefined;
    if (result.meta.copying || (result.meta.follow && args.byte_offset === undefined && !target)) { delay = 250; await waitRetry(250, signal); continue; }
    if (waiting) { await waitLogRetry(view, delay, signal); delay = Math.min(5000, delay * 2); continue; }
    if (!result.meta.follow || args.byte_offset !== undefined || !target) return;
    await streamLog(path, target, {regions, signal, snapshot});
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
 if (signal.aborted) { await response.body.cancel().catch(() => {}); return; }
 const source = JSON.stringify([path, target.node_id, target.container]);
 if (regions.streamReplay?.source !== source) {
  regions.streamReplay = {source, generation: 0, offset: 0, start: regions.output.textContent.length}; regions.streamCheckpoint = null;
 }
 const progress = regions.streamReplay;
 let snapshot = context.snapshot;
 if (snapshot && reconcileCheckpoint(regions, snapshot)) snapshot = null;
 const checkpoint = regions.streamCheckpoint;
 const cursor = checkpoint?.source === source && checkpoint.generation === progress.generation ? checkpoint.offset : 0;
 const reader = response.body.getReader(), decoder = new TextDecoder("utf-8", {ignoreBOM: true}), replay = Math.max(progress.offset, snapshot?.skip ?? cursor);
 const checkpointDecoder = snapshot ? new TextDecoder("utf-8", {ignoreBOM: true}) : null;
 let trailing = 0, received = 0, pending = new Uint8Array();
 try {
  while (!signal.aborted) {
   const part = await reader.read();
   if (signal.aborted) return;
   const bytes = part.value || new Uint8Array(), skip = Math.min(bytes.length, Math.max(0, replay - received));
   if (snapshot) {
    const start = Math.min(skip, Math.max(0, snapshot.skip - received));
    trailing += checkpointDecoder.decode(bytes.subarray(start, skip), {stream: true}).length;
    if (received + bytes.length >= replay) {
     const offset = followSnapshot(regions, snapshot.content, trailing);
     if (offset !== undefined) markLog(regions, snapshot.content, snapshot.marked, offset);
     if (offset !== undefined) regions.streamCheckpoint = {source, generation: progress.generation, offset: snapshot.skip, content: snapshot.content, end: offset + snapshot.content.length};
     progress.offset = replay; snapshot = null;
    }
   }
   received += bytes.length;
   if (bytes.length > skip) {
    const chunk = new Uint8Array(pending.length + bytes.length - skip);
    chunk.set(pending); chunk.set(bytes.subarray(skip), pending.length);
    const end = utf8End(chunk);
    appendLive(regions, decoder.decode(chunk.subarray(0, end)));
    pending = chunk.slice(end);
    progress.offset = received - pending.length;
   }
   if (part.done) {
    if (received < replay) {
     if (snapshot) {
      const boundary = regions.streamCheckpoint?.end ?? regions.output.textContent.length;
      const offset = followSnapshot(regions, snapshot.content, Math.max(0, regions.output.textContent.length - boundary));
      if (offset !== undefined) markLog(regions, snapshot.content, snapshot.marked, offset);
      if (offset !== undefined) regions.streamCheckpoint = {source, generation: progress.generation, offset: snapshot.skip, content: snapshot.content, end: offset + snapshot.content.length};
     }
     appendLive(regions, "source log rotated; earlier rerun output may be missing\n");
     progress.generation++; progress.offset = 0; progress.start = regions.output.textContent.length;
    }
    break;
   }
  }
 } finally { await reader.cancel().catch(() => {}); reader.releaseLock(); }
}
// The displayed checkpoint boundary survives native rotation. Its growth may
// capture text already streamed after that boundary; insert only what is new.
function reconcileCheckpoint(regions, snapshot) {
 const previous = regions.streamCheckpoint, progress = regions.streamReplay, shown = regions.output.textContent;
 if (previous?.source === progress.source && previous.content === snapshot.content) {
  previous.offset = snapshot.skip;
  markLog(regions, snapshot.content, snapshot.marked, previous.end - snapshot.content.length);
  return true;
 }
 let end, generation = progress.generation;
 if (previous && previous.source === progress.source && previous.end >= 0) {
  const overlap = logOverlap(previous.content, snapshot.content);
  if (!overlap && snapshot.content) return false;
  const added = snapshot.content.slice(overlap), trailing = shown.slice(previous.end);
  let shared = 0;
  while (shared < added.length && shared < trailing.length && added[shared] === trailing[shared]) shared++;
  const at = previous.end + shared;
  generation = at > progress.start ? progress.generation : previous.generation;
  end = previous.end + added.length;
  regions.streamCheckpoint = {source: progress.source, generation, offset: snapshot.skip, content: snapshot.content, end};
  appendLive(regions, added.slice(shared), logBoundary(regions.output, at));
 } else {
  if (shown !== snapshot.content) return false;
  regions.streamCheckpoint = {source: progress.source, generation, offset: snapshot.skip, content: snapshot.content, end: shown.length};
 }
 markLog(regions, snapshot.content, snapshot.marked, regions.streamCheckpoint.end - snapshot.content.length);
 return true;
}
// Leave only a valid, unfinished UTF-8 character for the next chunk or reconnect.
function utf8End(bytes) {
 let start = bytes.length - 1;
 while (start >= 0 && start >= bytes.length - 3 && (bytes[start] & 0xc0) === 0x80) start--;
 const first = bytes[start], size = first >= 0xc2 && first <= 0xdf ? 2 : first >= 0xe0 && first <= 0xef ? 3 : first >= 0xf0 && first <= 0xf4 ? 4 : 0;
 if (!size || bytes.length - start >= size) return bytes.length;
 const second = bytes[start + 1];
 if (second !== undefined && ((first === 0xe0 && second < 0xa0) || (first === 0xed && second > 0x9f) || (first === 0xf0 && second < 0x90) || (first === 0xf4 && second > 0x8f))) return bytes.length;
 return start;
}
function resetLog(regions, text) {
 if (regions.liveBytes !== undefined && regions.output.textContent === text) return;
 const next = {output: document.createElement("pre"), status: regions.status, liveBytes: 0, lines: 0, open: false};
 appendLive(next, text);
 regions.output.replaceChildren(...next.output.childNodes);
 regions.liveBytes = next.liveBytes; regions.lines = next.lines; regions.open = next.open;
 numberLines(regions);
}
// A retained assist checkpoint ends at a native byte cursor. Insert its new
// suffix before any native bytes already streamed past that cursor.
function followSnapshot(regions, content, trailing) {
 const shown = regions.output.textContent;
 if (trailing > shown.length) return;
 const prefix = shown.slice(0, shown.length - trailing);
 if (prefix.endsWith(content)) return prefix.length - content.length;
 const overlap = logOverlap(prefix, content), added = content.slice(overlap);
 appendLive(regions, added, logBoundary(regions.output, prefix.length));
 return prefix.length - overlap - (shown.length + added.length - regions.output.textContent.length);
}
// At handoff the retained text adds server lines between native source spans.
// Compare native text first, then insert only missing server lines in place.
function mergeSnapshot(regions, content, marked) {
 const trusted = new Set(marked), groups = [];
 let native = "";
 (content.match(/[^\n]*\n|[^\n]+$/g) || []).forEach((line, index) => {
  if (!trusted.has(index)) { native += line; return; }
  const previous = groups.at(-1);
  if (previous?.at === native.length) previous.text += line;
  else groups.push({at: native.length, text: line});
 });
 if (!native) return false;
 let shown = "", existing = new Map();
 for (const node of regions.output.childNodes) {
  if (node.nodeType === Node.ELEMENT_NODE && node.classList.contains("assist-banner")) existing.set(shown.length, (existing.get(shown.length) || "") + node.textContent);
  else shown += node.textContent;
 }
 const offset = shown.endsWith(native) ? shown.length - native.length : native.startsWith(shown) ? 0 : -1;
 if (offset < 0 || groups.some(group => !group.text.startsWith(existing.get(offset + group.at) || ""))) return false;
 if (native.startsWith(shown)) appendLive(regions, native.slice(shown.length));
 for (const group of groups) {
  const kept = existing.get(offset + group.at) || "", added = group.text.slice(kept.length);
  if (!added) continue;
  let at = 0, source = 0;
  for (const node of regions.output.childNodes) {
   const length = node.textContent.length, server = node.nodeType === Node.ELEMENT_NODE && node.classList.contains("assist-banner");
   if (!server && source + length > offset + group.at) { at += offset + group.at - source; break; }
   at += length; if (!server) source += length;
  }
  appendLive(regions, added, logBoundary(regions.output, at));
  markLog(regions, added, Array.from({length: newlines(added) + (added.endsWith("\n") ? 0 : 1)}, (_, i) => i), at);
 }
 return true;
}
// Longest suffix/prefix overlap, bounded by the snapshot rather than the log history.
function logOverlap(shown, content) {
 const lengths = new Uint32Array(content.length);
 for (let i = 1, match = 0; i < content.length; i++) {
  while (match && content[i] !== content[match]) match = lengths[match - 1];
  if (content[i] === content[match]) match++;
  lengths[i] = match;
 }
 let match = 0;
 for (let i = Math.max(0, shown.length - content.length); i < shown.length; i++) {
  const character = shown[i];
  while (match && (match === content.length || character !== content[match])) match = lengths[match - 1];
  if (character === content[match]) match++;
 }
 return match;
}
// Split only the affected text node. Earlier nodes and selections stay in place.
function logBoundary(output, offset) {
 for (const node of output.childNodes) {
  const length = node.textContent.length;
  if (!offset) return node;
  if (offset < length) {
   const next = node.splitText(offset), encoder = new TextEncoder();
   node.logBytes = encoder.encode(node.data).length; next.logBytes = encoder.encode(next.data).length;
   return next;
  }
  offset -= length;
 }
 return null;
}
function markLog(regions, content, marked, offset) {
 const shownLength = regions.output.textContent.length, wanted = new Map(), lines = content.match(/[^\n]*\n|[^\n]+$/g) || [], trusted = new Set(marked);
 let at = offset;
 lines.forEach((line, index) => { if (trusted.has(index) && at >= 0 && at + line.length <= shownLength) wanted.set(at, at + line.length); at += line.length; });
 let start = 0;
 for (const node of [...regions.output.childNodes]) {
  const end = start + node.textContent.length;
  if (node.nodeType === Node.ELEMENT_NODE && node.classList.contains("assist-banner") && start < at && end > offset) {
   if (wanted.get(start) === end) wanted.delete(start);
   else { node.querySelector(".assist-log-mark")?.remove(); node.replaceWith(...node.childNodes); }
  }
  start = end;
 }
 for (const [start, end] of wanted) {
  const after = logBoundary(regions.output, end), first = logBoundary(regions.output, start), span = h("span", {class: "assist-banner"});
  regions.output.insertBefore(span, first); span.logBytes = 0;
  for (let node = first; node !== after;) { const next = node.nextSibling; span.logBytes += node.logBytes; span.append(node); node = next; }
  if (span.textContent.startsWith("##### Oberth assist cycle ")) { const mark = assistMark(1); mark.classList.add("assist-log-mark"); span.prepend(mark); }
 }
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
function appendLive(regions, text, before = null) {
 if (regions.liveBytes === undefined) { const initial = regions.output.textContent; resetLog(regions, initial); }
 if (before && regions.streamReplay) {
  let at = 0;
  for (const node of regions.output.childNodes) { if (node === before) break; at += node.textContent.length; }
  if (at <= regions.streamReplay.start) regions.streamReplay.start += text.length;
 }
 const encoder = new TextEncoder(), decoder = new TextDecoder("utf-8", {ignoreBOM: true}), bytes = encoder.encode(text);
 for (let offset = 0; offset < bytes.length;) {
  let tail = before ? before.previousSibling : regions.output.lastChild;
  if (!tail || tail.nodeType !== Node.TEXT_NODE || tail.logBytes > 4092) { tail = document.createTextNode(""); tail.logBytes = 0; regions.output.insertBefore(tail, before); }
  let end = Math.min(offset + 4096 - tail.logBytes, bytes.length);
  while (end < bytes.length && (bytes[end] & 0xc0) === 0x80) end--;
  tail.appendData(decoder.decode(bytes.subarray(offset, end)));
  tail.logBytes += end - offset; regions.liveBytes += end - offset; offset = end;
 }
 regions.lines = (regions.lines || 0) + newlines(text);
 if (text) regions.open = !(before ? regions.output.lastChild.textContent : text).endsWith("\n");
 if (regions.liveBytes > 1048576) {
  regions.status.replaceChildren(empty(copy.logBound));
  while (regions.liveBytes > 1048576) {
   const head = regions.output.firstChild;
   let cut = regions.liveBytes - 1048576;
   if (cut >= head.logBytes || head.nodeType !== Node.TEXT_NODE) {
    regions.liveBytes -= head.logBytes; regions.lines -= newlines(head.textContent);
    if (regions.streamCheckpoint) regions.streamCheckpoint.end -= head.textContent.length;
    if (regions.streamReplay) regions.streamReplay.start -= head.textContent.length;
    head.remove(); continue;
   }
   const bytes = encoder.encode(head.data), before = head.data;
   while (cut < bytes.length && (bytes[cut] & 0xc0) === 0x80) cut++;
   head.data = decoder.decode(bytes.subarray(cut)); head.logBytes -= cut; regions.liveBytes -= cut;
   const removed = before.length - head.data.length;
   regions.lines -= newlines(before.slice(0, removed));
   if (regions.streamCheckpoint) regions.streamCheckpoint.end -= removed;
   if (regions.streamReplay) regions.streamReplay.start -= removed;
  }
 }
 numberLines(regions);
}
