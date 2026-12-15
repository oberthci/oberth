import {test} from 'node:test';
import assert from 'node:assert/strict';
import {mkdtemp,writeFile,readFile,rm} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join,relative} from 'node:path';
import {fileURLToPath} from 'node:url';
import {vendorGlyphs} from './vendor-glyphs.mjs';

test('vendor glyphs run the prepared producer with the service working directory',async t=>{
 const artifacts=await mkdtemp(join(tmpdir(),'vendor-producer-'));
 t.after(()=>rm(artifacts,{recursive:true,force:true}));
 const saved=process.env.OBERTH_UI_SERVICE_BINARY;
 t.after(()=>{if(saved===undefined)delete process.env.OBERTH_UI_SERVICE_BINARY;else process.env.OBERTH_UI_SERVICE_BINARY=saved;});
 const binary=join(artifacts,'service.test');process.env.OBERTH_UI_SERVICE_BINARY=relative(process.cwd(),binary);
 await writeFile(binary,`#!/bin/sh
set -eu
[ "$PWD" = '${fileURLToPath(new URL('../../internal/service/',import.meta.url)).replace(/\/$/,'')}' ]
[ "$*" = '-test.count=1 -test.timeout=5m -test.run=^TestVendorPresenceBrowserFixture$' ]
printf '[]' > "$OBERTH_VENDOR_PRESENCE_FIXTURE"
`,{mode:0o700});
 // The empty producer page set finishes before the ordinary glyph fixtures start.
 const stop=new Error('ordinary glyph cases reached');
 const client={artifacts:relative(process.cwd(),artifacts),cdp:async method=>{if(method==='Page.addScriptToEvaluateOnNewDocument')throw stop;}};
 await assert.rejects(vendorGlyphs(client),error=>error===stop);
 assert.equal(await readFile(join(artifacts,'vendor-presence.json'),'utf8'),'[]');
 assert.deepEqual(JSON.parse(await readFile(join(artifacts,'vendor-presence-checks.json'),'utf8')),[]);
});
