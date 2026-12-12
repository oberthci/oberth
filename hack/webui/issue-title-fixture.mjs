// Invented titles with the lengths, repository names and labels of a busy tracker.
export function issueTitleFixture(workspaceFixture) {
 const f=workspaceFixture(),at='2026-11-16T20:10:00Z';
 const T=[
 ['[cart][invoice][tags][api] Discount totals are rounded twice when a repeated coupon code is applied','storefront-cart',1,'todo',['security','toolchain']],
 ['[cart][api][mail] Send the order confirmation from one sender address per store','storefront-cart',1,'todo',['security']],
 ['[cart] Customer registration allows a second person with the same mail','storefront-cart',1,'waiting',[]],
 ['[mail][cart][api] Order confirmation sender: fixed address allows only one shop per mailbox (M1 many-shops)','storefront-mail',2,'todo',['p1']],
 ['[checkout][api][mail][delivery][cart] One price list for the 40 shops, with one shared tax file','storefront-checkout',2,'active',[]],
 ['[api] Two more delivery status reads go through the old/route, which the new WarehouseRules close in April','storefront-api',2,'waiting',['bug']],
 ['[api] Invoice test of monthly summary customer-rebate-sum fails intermittently in CI','storefront-api',2,'landed',['bug','ci','cli','p1']],
 ['[api] Address validator queries the wrong country list for street and places, so its checks pass on nothing','storefront-api',2,'waiting',[]],
 ['P2 docs: gift-voucher (direct-purchase) guide omits a second payment method steps that shop 1.0.372 requires','storefront-docs',2,'waiting',[]],
 ['P2: export weekly customer-discount-sum prints the order number as invoice-number; a hand-corrected order sum is unusable by the auditor','storefront-api',2,'review',['p2']],
 ['[api] Cancel-and-reorder keeps the basket locked while an old delivery is still scheduled','storefront-api',2,'review',[]],
 ['P1: delivery v0.13.223 never Ready in a country without the Cart prices','storefront-delivery',2,'review',['p1']],
 ['[shop] Cart page: no street address or VAT is checked before paying','storefront-shop',2,'review',[]],
 ['[api] Cart-page delivery option object without an address; checkout refuses a direct pickup on a summer weekend','storefront-api',2,'waiting',[]],
 ['[delivery] Obtain the parcel tracking link through Cart; basket reorder; named refusals','storefront-delivery',2,'waiting',[]],
 ['N agents online opens the Working issue list instead of a list of those N agents','oberth',3,'active',['ui']],
 ['Held-step tail returns stored output silently when the live read fails and the hold state is unknown','oberth',3,'active',[]],
 ['demo v0.30.47 test A: linked to a held demo run','oberth-colors',0,'active',[]],
 ['[ui] Rule checks: enforce R1-R8 on every view, theme and width','oberth',0,'review',['ui']],
 ['Fix typo','website',0,'todo',['docs']]];
 f.milestones=[[1,'M7 Faster by default (#1908)'],[2,'M1 A published basket that works'],[3,'Dogfood Oberth'],[4,'M2 Accessibility test equipment that can prove M1 every release'],[5,'Orders to zero (Dec 7 push)']].map(([id,title])=>({...f.milestones[0],id:100+id,title,milestone:undefined}));
 const base=f.issues[0];
 f.issues=T.map(([title,repo,m,work,labels],i)=>{
  const working=work==='active',idle=i%5===0&&work==='todo';
  const agent=repo.startsWith('storefront')?{owner:'sf-coders',agent:'sf-coders',host:'worker',vendor:'chatgpt'}:{owner:'Z-WORKERS',agent:'Z-WORKERS',host:'runner',vendor:'chatgpt'};
  const x={...base,id:2238-i,title,repo:'github/'+(repo.startsWith('oberth')?'oberthci/':'storefront/')+repo,upstream:'github',milestone:m?100+m:null,labels,work_status:work==='landed'?'active':work,delivery:work==='landed'?'landed':'none',state:'open',stale:false,activity:undefined,lock:undefined,branch:undefined,updated_at:at,waiting_reason:work==='waiting'&&i===5?'waits for shop 1.0.373 in June':undefined};
  if(working)x.lock={...agent,acquired_at:at,expires_at:'2026-11-16T21:18:00Z'};
  else if(work!=='todo'||idle)x.last_worker={...agent,ended_at:'2026-11-16T19:10:00Z',expires_at:'2026-11-16T19:10:00Z'};
  return x;});
 f.issues[0].activity=[['mcp','last call 40s ago','online'],['holder','sf-coders: sf-coders@worker','working'],['run','Branch run','running'],['push','Branch publication','delivered'],['promote','Promotion finished','failed'],['hold','Waiting for a fix','held']].map(([kind,summary,status],i)=>({time:at,kind,summary,status,actor:'sf-coders',calls:i===0?8:undefined,run_id:i===2?'22222222':undefined}));
 const c=r=>r.reduce((a,i)=>{a.open++;a[i.work_status]++;return a;},{working:0,agents:0,open:0,closed:0,todo:0,active:0,landed:0,released:0,stale:0,stale_active:0,waiting:0,review:0});
 for(const m of f.milestones)m.counts=c(f.issues.filter(i=>i.milestone===m.id));
 f.counts=c(f.issues);f.unassigned=c(f.issues.filter(i=>!i.milestone));
 return f;
}
