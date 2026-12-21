-- Invented single-repository history, matching the release copy's approximate shape.
INSERT INTO upstreams(name,org,kind,base_url,key_name) VALUES('origin','team','git','https://oberth.ci','source');
INSERT INTO repositories(id,upstream,name,canonical) VALUES(1,'origin','team/repo','origin/team/repo');
WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<8000)
INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,admission,step_count,steps_planned_exact,steps_pending,steps_passed,steps_failed)
SELECT printf('%032x',i),1,CASE WHEN i%10=0 THEN 'refs/heads/main' ELSE printf('refs/heads/topic-%d',i%80) END,
 CASE WHEN i%5=1 THEN 'failed' ELSE 'passed' END,0,
 json_object('actor',printf('worker-%d',i%20),'trigger','branch'),
 json_object('id',printf('%032x',i),'repo','origin/team/repo','ref',CASE WHEN i%10=0 THEN 'refs/heads/main' ELSE printf('refs/heads/topic-%d',i%80) END,
 'status',CASE WHEN i%5=1 THEN 'failed' ELSE 'passed' END,'object_sha',printf('%040x',i),'commit_sha',printf('%040x',i),
 'created_at',strftime('%Y-%m-%dT%H:%M:%SZ','2026-11-10',printf('+%d minutes',i)),
 'finished_at',strftime('%Y-%m-%dT%H:%M:%SZ','2026-11-10',printf('+%d minutes',i+1)), 'detail',printf('%0256d',i)),
 json_object('workflow',json_object('padding',printf('%08192d',i)),
 'plan',json_object('exact',json('true'),'entries',json('[{"plan_path":"build","name":"build"}]'))),1,1,0,i%5<>1,i%5=1 FROM n;
WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<60)
INSERT INTO promotions(id,repo_id,run_id,revision,status,caller,value)
SELECT printf('promotion-%d',i),1,printf('%032x',i*10),1,'passed','{}',json_object('id',printf('promotion-%d',i),
 'source_run_id',printf('%032x',i*10),'target_ref','refs/heads/main','result_sha',printf('%040x',i*10),'detail',printf('%01500d',i)) FROM n;
WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<650)
INSERT INTO publications(id,repo_id,run_id,status,value)
SELECT printf('delivery-%d',i),1,printf('%032x',((i-1)%60+1)*10),'delivered',json_object('id',printf('delivery-%d',i),
 'promotion_id',printf('promotion-%d',(i-1)%60+1),'ref','refs/heads/main','object_sha',printf('%040x',((i-1)%60+1)*10),
 'commit_sha',printf('%040x',((i-1)%60+1)*10),'updated_at','2026-11-10T00:00:00Z') FROM n;
WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<200)
INSERT INTO issues(id,revision,upstream,repo,state,value)
SELECT i,1,'origin','origin/team/repo','closed',json_object('id',i,'revision',1,'upstream','origin','repo','origin/team/repo','kind','manual',
 'title','Invented task','body','Invented body','state','closed','created_at','2026-11-01T00:00:00Z',
 'updated_at','2026-11-10T00:00:00Z','closed_at','2026-11-10T00:00:00Z') FROM n;
INSERT INTO audit(actor,action,resource_type,resource_id,created_at,details,previous,hash)
SELECT 'operator','issue.close','issue',cast(id AS TEXT),'2026-11-10T00:00:00Z','{}','','' FROM issues;
