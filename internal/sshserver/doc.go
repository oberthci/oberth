// Package sshserver authenticates scoped Git sessions and reports accepted push runs.
//
// Refusal diagnostics contain only the key fingerprint and type, remote address,
// fixed reason and repository when known. At 1024 entries the table suppresses
// new unregistered fingerprints, with a counted summary at most once a minute.
// Revoked and scope refusals can exceed the cap; all fingerprints retain their
// one-minute limit. Expired entries are swept only when the table is full.
//
// Spec: docs/plans/c6-source-delivery.md#git-and-endpoint-budgets
package sshserver
