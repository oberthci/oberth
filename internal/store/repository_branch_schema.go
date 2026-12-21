package store

// Delivery order is independent of the tested run's creation or sequence.
// Indexing the existing JSON lets publication writes maintain the lookup.
const publicationBranchSchema = `
CREATE INDEX publication_branch_delivery ON publications(repo_id,json_extract(value,'$.ref'),
 rtrim(json_extract(value,'$.updated_at'),'Z') DESC) WHERE status='delivered';
`
