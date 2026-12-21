package store

// Keep one-run proof reads independent of unrelated promotions and deliveries.
// TEXT affinity lets correlated run/promotion IDs constrain both index keys.
const proofLogSchema = `
CREATE INDEX promotion_source_run ON promotions(repo_id,CAST(json_extract(value,'$.source_run_id') AS TEXT));
CREATE INDEX publication_promotion_delivery ON publications(repo_id,CAST(json_extract(value,'$.promotion_id') AS TEXT)) WHERE status='delivered';
CREATE INDEX publication_object_delivery ON publications(repo_id,json_extract(value,'$.ref'),
 json_extract(value,'$.object_sha'),rtrim(json_extract(value,'$.updated_at'),'Z') DESC) WHERE status='delivered';
CREATE INDEX run_trimmed ON runs(id,repo_id,sequence) WHERE archive_trimmed=1;
`
