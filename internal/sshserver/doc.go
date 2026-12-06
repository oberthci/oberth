// Package sshserver authenticates scoped Git sessions and reports accepted push runs.
//
// Refusal diagnostics contain only the key fingerprint and type, remote address,
// fixed reason and repository when known. A full 1024-entry table suppresses new
// fingerprints until lazy expiry; live entries retain their one-minute limit.
//
// Spec: docs/plans/c6-source-delivery.md#git-and-endpoint-budgets
package sshserver
