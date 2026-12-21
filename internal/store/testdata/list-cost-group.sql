-- Invented multi-repository history: counts follow the review copy; contents and distribution are synthetic.
INSERT INTO upstreams(name,org,kind,base_url,key_name) VALUES('origin','team','git','https://oberth.ci','source');
WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<19)
INSERT INTO repositories(id,upstream,name,canonical)
SELECT i,'origin',printf('team/cost-%02d',i),printf('origin/team/cost-%02d',i) FROM n;
WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<861)
INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,admission,step_count,steps_planned_exact,steps_pending,steps_passed,steps_failed)
SELECT printf('%032x',i),1+(i-1)%19,CASE WHEN i%10=0 THEN 'refs/heads/main' ELSE printf('refs/heads/topic-%d',i%80) END,
 CASE WHEN i%5=1 THEN 'failed' ELSE 'passed' END,0,
 json_object('actor',printf('worker-%d',i%20),'trigger','branch'),
 json_object('id',printf('%032x',i),'repo',printf('origin/team/cost-%02d',1+(i-1)%19),'ref',CASE WHEN i%10=0 THEN 'refs/heads/main' ELSE printf('refs/heads/topic-%d',i%80) END,
 'status',CASE WHEN i%5=1 THEN 'failed' ELSE 'passed' END,'object_sha',printf('%040x',i),'commit_sha',printf('%040x',i),
 'created_at',strftime('%Y-%m-%dT%H:%M:%SZ','2026-11-10',printf('+%d minutes',i)),
 'finished_at',strftime('%Y-%m-%dT%H:%M:%SZ','2026-11-10',printf('+%d minutes',i+1)), 'detail',printf('%0256d',i)),
 json_object('workflow',json_object('padding',printf('%08192d',i)),
 'plan',json_object('exact',json('true'),'entries',json('[{"plan_path":"build","name":"build"}]'))),1,1,0,i%5<>1,i%5=1 FROM n;
WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<321)
INSERT INTO promotions(id,repo_id,run_id,revision,status,caller,value)
SELECT printf('promotion-%d',i),1+(i-1)%19,printf('%032x',i),1,'passed','{}',json_object('id',printf('promotion-%d',i),
 'source_run_id',printf('%032x',i),'target_ref','refs/heads/main','result_sha',printf('%040x',i),'detail',printf('%01500d',i)) FROM n;
WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<1180)
INSERT INTO publications(id,repo_id,run_id,status,value)
SELECT printf('delivery-%d',i),1+((i-1)%321)%19,printf('%032x',(i-1)%321+1),'delivered',json_object('id',printf('delivery-%d',i),
 'promotion_id',printf('promotion-%d',(i-1)%321+1),'ref','refs/heads/main','object_sha',printf('%040x',(i-1)%321+1),
 'commit_sha',printf('%040x',(i-1)%321+1),'updated_at',strftime('%Y-%m-%dT%H:%M:%SZ','2026-11-11',printf('+%d seconds',i))) FROM n;
WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<2113)
INSERT INTO issues(id,revision,upstream,repo,state,value)
SELECT i,1,'origin',printf('origin/team/cost-%02d',1+(i-1)%19),CASE WHEN i%17=0 THEN 'open' ELSE 'closed' END,json_object('id',i,'revision',1,'upstream','origin','repo',printf('origin/team/cost-%02d',1+(i-1)%19),'kind','manual',
 'title','Invented task','body',printf('%08000d',i),'state',CASE WHEN i%17=0 THEN 'open' ELSE 'closed' END,'created_at','2026-11-01T00:00:00Z',
 'updated_at','2026-11-10T00:00:00Z','closed_at','2026-11-10T00:00:00Z') FROM n;
INSERT INTO audit(actor,action,resource_type,resource_id,created_at,details,previous,hash)
SELECT 'operator','issue.close','issue',cast(id AS TEXT),'2026-11-10T00:00:00Z','{}','','' FROM issues WHERE state='closed';

-- Shared immutable exports and a broad plan exercise the actual list projection.
INSERT INTO payloads(digest,value) VALUES('invented-cost-export',json_object(
 'default_branch',json_object('ref','refs/heads/main'),'padding',printf('%08000d',1)));
UPDATE runs SET summary=json_set(summary,'$.failure.failed_step','build'),
 admission=json_set(admission,'$.source_bindings',json((
 WITH RECURSIVE n(i) AS (VALUES(0) UNION ALL SELECT i+1 FROM n WHERE i<40)
 SELECT json_group_array(json_object('descriptor',json_object('kind',CASE WHEN i=0 THEN 'main' ELSE 'auxiliary' END),
 'export',json_object('$payload','invented-cost-export'))) FROM n)),
 '$.plan.entries',json((
 WITH RECURSIVE n(i) AS (VALUES(0) UNION ALL SELECT i+1 FROM n WHERE i<110)
 SELECT json_group_array(json_object('plan_path',CASE WHEN i=0 THEN 'build' ELSE printf('test-%03d',i) END,
 'name',CASE WHEN i=0 THEN 'build' ELSE printf('test %03d',i) END,'source_scope','main',
 'credential_intent',json('true'),'hold_eligible',json('true'),'hold_armed',json('true'))) FROM n)));
