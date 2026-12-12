export const runWords=['queued','running','passed','failed','cancelled'];
export const stepWords=['pending','queued','running','held','passed','failed','skipped','unknown'];

// Each rule consumes the same geometry; no rule gets its own page reload.
export function ruleFailures(facts) {
 const failures=[];
 for(const panel of facts.panels||[])if(panel.columns>1?!panel.right:!panel.above)failures.push({rule:"#2359",...panel});
 for(const row of facts.rows)if(!row.oneLine||!row.beside||row.sideways||row.singleRow===false)failures.push({rule:'G1',...row});
 for(const region of facts.regions)if(region.scroll>region.client+1||region.left<-.5||region.right>facts.regions[0].client+.5)failures.push({rule:'G2',...region});
 for(const word of facts.words)if(!(word.step?stepWords:runWords).includes(word.text))failures.push({rule:'G3',...word});
 for(const message of facts.messages)if(message.ellipsis||!message.whole)failures.push({rule:'G4',...message});
 const vocabulary=vocabularyFailures({messages:facts.messages.map(message=>message.text).join('\n')},{rendered:true});
 if(facts.vocabulary?.issues)vocabulary.push(...vocabularyFailures({labels:facts.vocabulary.labels},{issues:true,rendered:true}));
 for(const {path:source,...finding} of vocabulary)failures.push({...finding,source});
 for(const count of facts.counts)if(!Number.isInteger(count.count)||count.count!==count.rows||!count.destination)failures.push({rule:'G6',...count});
 for(const exposure of facts.exposures)failures.push({rule:'G8',...exposure});
 for(const label of facts.labels)if(!label.whole||label.breaks.length)failures.push({rule:'G10',...label});
 return failures;
}

export const canonicalVocabulary=[
 {canonical:'held for a fix',synonyms:['held for debugging','debugging hold']},
 {canonical:'Agent',synonyms:['Holder','Assignee','Account'],issues:true}
];

export function vocabularyFailures(sources,{issues=false,rendered=false}={}) {
 const failures=[];
 for(const [path,text] of Object.entries(sources))for(const entry of canonicalVocabulary){
  if(entry.issues&&!issues)continue;
  for(const word of entry.synonyms){
   const variants=entry.issues&&!rendered?word+'|'+word.toUpperCase():word;
   const pattern=new RegExp('\\b(?:'+variants+')'+(entry.issues?'s?':'')+'\\b',rendered||!entry.issues?'i':'');
   if(pattern.test(text))failures.push({rule:'G5',path,canonical:entry.canonical,word});
  }
 }
 return failures;
}

export function legacyURLs(sources) {
 const failures=[];
 for(const [path,text] of Object.entries(sources)){
  const legacyIssues=/\bissueFilterView\b|const\s+issueChoice\s*=[^;]*["'](?:state|work_status|stale)["']/;
  const aliasRunLink=/["']\/runs\?["']\s*\+\s*params\(\{\s*repo\s*[:,}]|["']\/runs\?repo=/;
  const aliasRunRead=/(?:get|has|delete)\(["']repo["']\)/;
  const runReader=/app\.js$/.test(path)?text.match(/function escapeTarget\([\s\S]*?\n\}/)?.[0]||text:text;
  if(legacyIssues.test(text)||aliasRunLink.test(text)||(/(?:run-views|app)\.js$/.test(path)&&aliasRunRead.test(runReader)))failures.push({rule:'G11',path});
 }
 return failures;
}

export function ruleCoverage(facts,view) {
 const missing=[],path=new URL(view,'http://fixture').pathname;
 const floor=(measurement,actual,minimum,exact=false)=>{
  if(exact?actual!==minimum:actual<minimum)missing.push({rule:'coverage',view,measurement,minimum,actual});
 };
 floor('G8 attributes',facts.scanned?.attributes||0,1);
 floor('rows',facts.targets?.rows||0,1);floor('regions',facts.regions.length,1);floor('labels',facts.labels.length,5);
 if(['/runs','/repos'].includes(path)){
  floor('counts',facts.counts.length,1,true);
 }
 if(path==='/runs')floor('run words',facts.targets?.words||0,1);
 if(path==='/status')floor('setting sources',facts.targets?.settings||0,1);
 if(path.startsWith('/runs/')){
  floor('run trigger targets',facts.targets?.triggers||0,1);
  floor('run words',facts.words.filter(word=>!word.step).length,1);
  floor('step words',facts.words.filter(word=>word.step).length,1);
  if(facts.words.some(word=>!word.step&&['failed','held'].includes(word.text)))floor('run reasons',facts.messages.filter(message=>message.kind==='run-reason').length,1);
 }
 return missing;
}
