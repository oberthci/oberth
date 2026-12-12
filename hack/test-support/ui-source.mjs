import {readFile} from 'node:fs/promises';
import {resolve} from 'node:path';
// Raw-source VM tests receive the same constant prelude as the served asset.
export async function uiSource(name,{directory,activityLimit}={}) {
 directory??=process.env.OBERTH_UNIT_UI_DIR;
 const body=await readFile(directory?resolve(directory,name):new URL('../../internal/api/ui/'+name,import.meta.url),'utf8');
 if(name!=='issue-data.js')return body;
 const model=await readFile(new URL('../../internal/model/issue_evidence.go',import.meta.url),'utf8');
 const limit=activityLimit??Number(model.match(/const IssueActivityLimit = (\d+)/)[1]);
 return body.replace('"use strict";', '"use strict";\nconst issueActivityLimit = '+limit+';');
}
