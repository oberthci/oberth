package argojob

import "maps"

// Status reads an immutable view even if it arrives just before a scan starts.
// Mutations publish before unlocking; scan entry publishes a held receipt while
// authority-changing requests remain serialized by mu.
func (o *holdOwner) publishStatusLocked(scanning bool) {
	o.scanStatus.Store(&holdOwner{
		runtime: holdRuntime{now: o.runtime.now}, config: o.config, generation: o.generation,
		since: o.since, heldSince: o.heldSince, offeredAt: o.offeredAt, nativeDeadline: o.nativeDeadline,
		deadline: o.deadline, pausedAt: o.pausedAt, pickedUp: o.pickedUp,
		results: maps.Clone(o.results), originalExit: o.originalExit,
		commandDuration: o.commandDuration, closed: o.closed,
		closing: o.closing && !scanning, captured: o.captured, rerun: o.rerun,
		rerunRefusal: o.rerunRefusal,
		pendingRerun: o.pendingRerun,
	})
}

func (o *holdOwner) unlock() {
	o.publishStatusLocked(false)
	o.mu.Unlock()
}
