import {uiSource} from '../test-support/ui-source.mjs';
import assert from 'node:assert/strict';
import {test} from 'node:test';
test('agents stylesheet has no unused batch row selector',async()=>{
 assert.doesNotMatch(await uiSource('issues.css'),/\.agents-batch\b/);
});
