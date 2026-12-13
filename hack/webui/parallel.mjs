import {stepGroupGeometry} from './step-group-geometry.mjs';
import {check} from './cdp.mjs';

export async function parallel(client) {
 await stepGroupGeometry(client);
 const results=[];
 for(const width of [1440,700,320]) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  await client.loaded('/runs/88888888','.steps a.row');
  const result=await client.evaluate(`(()=>{const rows=[...document.querySelectorAll('.steps a.row')],groups=[...document.querySelectorAll('.parallel-steps')];return {keys:rows.map(row=>row.dataset.key),groups:groups.map(group=>({members:group.querySelectorAll('.row').length,width:group.querySelector('.parallel-rail').getBoundingClientRect().width})),rows:rows.map(row=>({height:row.getBoundingClientRect().height,left:row.querySelector('.step-label').getBoundingClientRect().left})),selected:rows.find(row=>row.getAttribute('aria-current')==='step')?.dataset.key,overflow:document.documentElement.scrollWidth>innerWidth};})()`);
  check(result.keys.length===44&&result.groups.map(group=>group.members).join(',')==='3,4,10,6,2,3,3,3'&&result.groups.every(group=>group.width===1),'plan parallel groups changed '+JSON.stringify(result));
  check(result.rows.every(row=>row.height===36&&Math.abs(row.left-result.rows[0].left)<.5)&&result.selected==='install-systemd-tools'&&!result.overflow,'design A grouped rows wrap, misalign or lose selection '+JSON.stringify({width,result}));
  results.push({width,...result});
 }
 return results;
}
