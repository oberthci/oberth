package gitport

import "time"

// ForgeWaitLimit covers the SSH shim's ten-second dial and ten-second
// handshake, with ten seconds for the response and local checks.
const ForgeWaitLimit = 30 * time.Second

// CachedHeadWait lets an eligible recent cache decide promptly while the
// shared forge job continues. Reads that need a live answer use ForgeWaitLimit.
const CachedHeadWait = 3 * time.Second

// AdmissionReserve leaves time to decide and report a bounded refusal after
// a full forge wait. Both the receive gate and application use this budget.
const AdmissionReserve = 10 * time.Second
const AdmissionWaitLimit = ForgeWaitLimit + AdmissionReserve
