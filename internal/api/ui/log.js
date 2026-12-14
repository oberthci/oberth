"use strict";
const logRotation = "source log rotated; earlier rerun output may be missing\n";
// Step log reading and the live log tail; they use the shared helpers of app.js, which loads after this file.
function commandLogSource(logs = [], nodeID) {
 const sources = logs.filter(item => (nodeID === undefined || item.node_id === nodeID) && !["oberth-hold-install", "oberth-pod-evidence"].includes(item.container));
 return sources.find(item => item.container === "main") || sources[0];
}
function logMessage(view, result) {
 if (result.display_reason) return plainReason(result.display_reason);
 if (view.logStep?.status === "held" && result.meta.follow) return "";
 return result.meta.reason || (result.content ? "" : copy.emptyLog[0]);
}
async function loadLog(view, path, args, regions, restart) {
 if (restart) { regions.controls.replaceChildren(); view.logs.abort(); view.logs = new AbortController(); regions.streamSource = null; regions.streamCheckpoint = null; regions.streamReplay = null; }
 const signal = view.logs.signal;
 let delay = 250, observedStep, observedContent;
 view.logBusy = true; view.logDirty = false; view.logReload = () => regions.reload ? regions.reload(false, args.byte_offset) : loadLog(view, path, args, regions, false);
 try {
  while (!signal.aborted) {
   if (document.hidden) await visibleLog(signal);
   if (signal.aborted) return;
   let streaming = false;
   try {
    const step = view.logStep;
    if (args.step !== undefined && ["pending", "queued"].includes(step?.status) && !step.started_at) { regions.status.replaceChildren(empty(copy.notStartedLog)); return; }
    const native = args.container !== undefined;
    const result = await get(path + (native ? "/containerlog?" : "/logs?") + params({tail: true, limit: 500, ...args, raw: true}), signal);
    if (signal.aborted) return;
    const target = native ? args : commandLogSource(result.containers, result.containers?.at(-1)?.node_id);
    const following = result.meta.follow && args.byte_offset === undefined && target;
    let snapshot;
    if (following) {
     const source = JSON.stringify([path, target.node_id, target.container]);
     const skip = result.meta.follow_skip_bytes || 0;
     if (regions.streamSource !== source) {
      resetLog(regions, skip || result.meta.assist_lines?.length ? result.content || "" : "");
      regions.streamReplay = null; regions.streamSource = source; regions.streamCheckpoint = null;
     }
     if (skip || result.meta.assist_lines?.length || regions.output.querySelector(".assist-banner")) snapshot = {content: result.content || "", marked: result.meta.assist_lines || [], skip, generation: result.meta.follow_generation || 0};
    } else {
     const content = result.content || "", shown = regions.output.textContent;
     const keep = regions.streamSource && (result.meta.copying || result.meta.waiting || shown.endsWith(content) || shown.startsWith(content));
     const checkpoint = regions.streamCheckpoint;
     const continued = checkpoint && content.startsWith(checkpoint.content) && reconcileCheckpoint(regions, {content, marked: result.meta.assist_lines || [], skip: result.meta.follow_skip_bytes || 0, generation: result.meta.follow_generation || 0});
     const merged = continued || (regions.streamSource && !result.meta.copying && !result.meta.waiting && result.meta.assist_lines?.length && mergeSnapshot(regions, content, result.meta.assist_lines));
     if (!merged && !keep && content !== shown && content.startsWith(shown)) appendLive(regions, content.slice(shown.length));
     else if (!merged && !keep && content !== shown) { resetLog(regions, content); regions.streamSource = null; regions.streamCheckpoint = null; regions.streamReplay = null; }
    }
    const content = result.content || "", shown = regions.output.textContent;
    const markOffset = shown.startsWith(content) ? 0 : shown.lastIndexOf(content);
    if (!following && markOffset >= 0 && (result.meta.assist_lines?.length || regions.output.querySelector(".assist-banner"))) markLog(regions, content, result.meta.assist_lines || [], markOffset);
    regions.update?.(result);
    const message = logMessage(view, result);
    const status = message ? [h("p", {}, message)] : [];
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
    streaming = true;
    await streamLog(path, target, {regions, signal, snapshot, generation: result.meta.follow_generation || 0});
    await waitRetry(readSpacing, signal);
   } catch (error) {
    if (signal.aborted) return;
    if (args.step !== undefined && error.code === "not_found") {
     const step = view.logStep, attempt = step?.attempts?.[view.logAttempt];
     const noPod = !attempt?.pod_name && !step?.logs?.some(log => args.node_id === undefined || log.node_id === args.node_id);
     const absent = noPod && ["passed", "failed", "cancelled", "skipped"].includes(attempt?.status || step?.status);
     const ended = ["passed", "failed", "cancelled"].includes(view.runStatus);
     const message = absent ? copy.absentAttemptLog : ended ? copy.unstoredAttemptLog : copy.waitingAttemptLog;
     regions.status.replaceChildren(empty(message)); regions.update?.({meta: {reason: message[0]}});
     if (absent) return;
     await waitLogRetry(view, error.retry || 5000, signal); continue;
    }
    if (streaming || !trouble(error)) showError(error, regions.status);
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
 const generation = context.generation ?? context.snapshot?.generation ?? 0;
 if (regions.streamReplay?.source !== source) {
  regions.streamReplay = {source, generation, offset: 0, rotated: false}; regions.streamCheckpoint = null;
 }
 const progress = regions.streamReplay;
 const advanced = generation > progress.generation;
 if (advanced) progress.generation = generation;
 let snapshot = context.snapshot;
 const reconciled = snapshot && reconcileCheckpoint(regions, snapshot);
 if (reconciled) snapshot = null;
 if (advanced) { progress.offset = reconciled?.offset || 0; progress.rotated = false; }
 const checkpoint = regions.streamCheckpoint;
 const cursor = !progress.rotated && checkpoint?.source === source && checkpoint.generation === progress.generation ? checkpoint.offset : 0;
 const snapshotSkip = !progress.rotated && snapshot?.generation === progress.generation ? snapshot.skip : 0;
 const reader = response.body.getReader(), decoder = new TextDecoder("utf-8", {ignoreBOM: true}), replay = Math.max(progress.offset, snapshot ? snapshotSkip : cursor);
 const checkpointDecoder = snapshot ? new TextDecoder("utf-8", {ignoreBOM: true}) : null;
 let trailing = 0, received = 0, pending = new Uint8Array();
 try {
  while (!signal.aborted) {
   const part = await reader.read();
   if (signal.aborted) return;
   const bytes = part.value || new Uint8Array(), skip = Math.min(bytes.length, Math.max(0, replay - received));
   if (snapshot) {
    const start = Math.min(skip, Math.max(0, snapshotSkip - received));
    trailing += checkpointDecoder.decode(bytes.subarray(start, skip), {stream: true}).length;
    if (received + bytes.length >= replay) {
     const offset = followSnapshot(regions, snapshot.content, trailing);
     if (offset !== undefined) markLog(regions, snapshot.content, snapshot.marked, offset);
     if (offset !== undefined) regions.streamCheckpoint = {source, generation: snapshot.generation, offset: snapshot.skip, content: snapshot.content, end: offset + snapshot.content.length};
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
      if (offset !== undefined) regions.streamCheckpoint = {source, generation: snapshot.generation, offset: snapshot.skip, content: snapshot.content, end: offset + snapshot.content.length};
     }
     progress.rotationStart = regions.output.textContent.length;
     appendLive(regions, logRotation);
     // Local rotations can outnumber captures. Retire the captured cursor until
     // server metadata advances, without incrementing its generation here.
     progress.rotated = true; progress.offset = 0;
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
 let offset = 0;
 if (previous?.source === progress.source && previous.content === snapshot.content) {
  previous.offset = snapshot.skip; previous.generation = snapshot.generation;
  markCheckpoint(regions, snapshot, previous);
  return {offset};
 }
 if (previous && previous.source === progress.source && previous.end >= 0) {
  const overlap = logOverlap(previous.content, snapshot.content);
  if (!overlap && snapshot.content) return false;
  const removed = previous.content.length - overlap;
  const gaps = (previous.gaps || []).filter(gap => gap.at >= removed).map(gap => ({at: gap.at - removed, length: gap.length}));
  let rotation = -1, at = 0, native = "";
  if (snapshot.generation !== previous.generation && progress.rotated && progress.rotationStart >= previous.end) {
   const trusted = new Set(snapshot.marked);
   (snapshot.content.match(/[^\n]*\n|[^\n]+$/g) || []).forEach((line, index) => {
    if (trusted.has(index) && line === logRotation) { rotation = at; native = ""; }
    else if (rotation >= 0 && !trusted.has(index)) native += line;
    at += line.length;
   });
  }
  let end;
  if (rotation >= overlap) {
   // Preserve locally displayed progress only when the captured native prefix
   // matches this observed rotation; numeric offsets alone cannot bind it.
   if (new TextEncoder().encode(native).length === snapshot.skip && shown.slice(progress.rotationStart + logRotation.length).startsWith(native)) offset = progress.offset;
   const before = insertCheckpoint(regions, snapshot, overlap, rotation, previous.end);
   if (progress.rotationStart > before) gaps.push({at: rotation, length: progress.rotationStart - before});
   const start = rotation + logRotation.length, firstLine = newlines(snapshot.content.slice(0, start));
   const merged = mergeSnapshot(regions, snapshot.content.slice(start), snapshot.marked.filter(line => line >= firstLine).map(line => line - firstLine), progress.rotationStart + logRotation.length);
   end = merged ? regions.output.textContent.length : insertCheckpoint(regions, snapshot, rotation, snapshot.content.length, progress.rotationStart);
  } else end = insertCheckpoint(regions, snapshot, overlap, snapshot.content.length, previous.end);
  regions.streamCheckpoint = {source: progress.source, generation: snapshot.generation, offset: snapshot.skip, content: snapshot.content, end, gaps};
 } else {
  if (shown !== snapshot.content) return false;
  regions.streamCheckpoint = {source: progress.source, generation: snapshot.generation, offset: snapshot.skip, content: snapshot.content, end: shown.length};
 }
 markCheckpoint(regions, snapshot, regions.streamCheckpoint);
 return {offset};
}
function insertCheckpoint(regions, snapshot, start, end, at) {
 const content = snapshot.content.slice(start, end), trailing = regions.output.textContent.slice(at);
 let shared = 0;
 while (shared < content.length && shared < trailing.length && content[shared] === trailing[shared]) shared++;
 appendLive(regions, content.slice(shared), logBoundary(regions.output, at + shared));
 const removed = trailing.length + at + content.length - shared - regions.output.textContent.length;
 return at + content.length - removed;
}
// Uncaptured native history remains between retained pieces. Map provenance
// through those gaps, including when only the server's markings change.
function markCheckpoint(regions, snapshot, checkpoint) {
 const gaps = checkpoint.gaps || [];
 let start = 0, at = checkpoint.end - snapshot.content.length - gaps.reduce((total, gap) => total + gap.length, 0);
 for (const gap of [...gaps, {at: snapshot.content.length, length: 0}]) {
  const firstLine = newlines(snapshot.content.slice(0, start));
  markLog(regions, snapshot.content.slice(start, gap.at), snapshot.marked.filter(line => line >= firstLine).map(line => line - firstLine), at);
  at += gap.at - start + gap.length; start = gap.at;
 }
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
function mergeSnapshot(regions, content, marked, from = 0) {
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
 for (let node = logBoundary(regions.output, from); node; node = node.nextSibling) {
  if (node.nodeType === Node.ELEMENT_NODE && node.classList.contains("assist-banner")) existing.set(shown.length, (existing.get(shown.length) || "") + node.textContent);
  else shown += node.textContent;
 }
 const offset = shown.endsWith(native) ? shown.length - native.length : native.startsWith(shown) ? 0 : -1;
 if (offset < 0 || groups.some(group => !group.text.startsWith(existing.get(offset + group.at) || ""))) return false;
 if (native.startsWith(shown)) appendLive(regions, native.slice(shown.length));
 for (const group of groups) {
  const kept = existing.get(offset + group.at) || "", added = group.text.slice(kept.length);
  if (!added) continue;
  let at = from, source = 0;
  for (let node = logBoundary(regions.output, from); node; node = node.nextSibling) {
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
 if (regions.decorate) { decorateLog(regions); return; }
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
 if (before && regions.streamReplay?.rotationStart !== undefined) {
  let at = 0;
  for (const node of regions.output.childNodes) { if (node === before) break; at += node.textContent.length; }
  if (at <= regions.streamReplay.rotationStart) regions.streamReplay.rotationStart += text.length;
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
    if (regions.streamReplay?.rotationStart !== undefined) regions.streamReplay.rotationStart -= head.textContent.length;
    head.remove(); continue;
   }
   const bytes = encoder.encode(head.data), before = head.data;
   while (cut < bytes.length && (bytes[cut] & 0xc0) === 0x80) cut++;
   head.data = decoder.decode(bytes.subarray(cut)); head.logBytes -= cut; regions.liveBytes -= cut;
   const removed = before.length - head.data.length;
   regions.lines -= newlines(before.slice(0, removed));
   if (regions.streamCheckpoint) regions.streamCheckpoint.end -= removed;
   if (regions.streamReplay?.rotationStart !== undefined) regions.streamReplay.rotationStart -= removed;
  }
 }
 numberLines(regions);
}

// Highlight ranges leave raw text, stream checkpoints and trusted assist spans intact.
function decorateLog(regions) {
 if (regions.paintPending) return;
 regions.paintPending = true;
 requestAnimationFrame(() => {
  regions.paintPending = false;
  if (!regions.output.isConnected) return;
  const text = regions.output.textContent, walker = document.createTreeWalker(regions.output, NodeFilter.SHOW_TEXT), nodes = [];
  let node, offset = 0;
  while ((node = walker.nextNode())) { nodes.push({node, start: offset, end: offset + node.length}); offset += node.length; }
  if (!nodes.length) { regions.gutter.replaceChildren(); return; }
  let index = 0, at = 0;
  const point = offset => { while (index < nodes.length - 1 && nodes[index].end < offset) index++; return [nodes[index].node, offset - nodes[index].start]; };
  const commands = new Highlight(), errors = new Highlight(), numbers = [], style = getComputedStyle(regions.output), height = parseFloat(style.lineHeight);
  const short = Math.floor(regions.output.clientWidth / (parseFloat(style.fontSize) * 2));
  for (const [i, line] of (text.match(/[^\n]*\n|[^\n]+$/g) || []).entries()) {
   const command = /^\s*[$>]\s/.test(line), error = /\b(?:FAIL(?:ED)?|ERROR|error:|exit status [1-9]|exited with code [1-9])/.test(line);
   let lines = 1;
   if (command || error || line.replace(/\t/g, "        ").length > short) {
    const range = document.createRange(), start = point(at), end = point(at + line.replace(/\n$/, "").length);
    range.setStart(...start); range.setEnd(...end);
    lines = Math.max(1, Math.ceil(range.getBoundingClientRect().height / height));
    if (command) commands.add(range);
    if (error) errors.add(range);
   }
   numbers.push((i + 1) + "\n" + "\n".repeat(lines - 1));
   at += line.length;
  }
  regions.gutter.textContent = numbers.join("");
  CSS.highlights.set("log-command", commands); CSS.highlights.set("log-error", errors);
 });
}
