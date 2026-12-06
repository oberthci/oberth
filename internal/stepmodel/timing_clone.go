package stepmodel

import "slices"

func (t NativeTiming) Clone() NativeTiming {
	t.Cutoff = clonePointer(t.Cutoff)
	t.Attempts = slices.Clone(t.Attempts)
	for i := range t.Attempts {
		t.Attempts[i] = t.Attempts[i].clone()
	}
	t.Causes = slices.Clone(t.Causes)
	for i := range t.Causes {
		t.Causes[i].Details = slices.Clone(t.Causes[i].Details)
	}
	t.Sources = slices.Clone(t.Sources)
	for i := range t.Sources {
		t.Sources[i].LastTrusted = clonePointer(t.Sources[i].LastTrusted)
	}
	t.Gaps = slices.Clone(t.Gaps)
	for i := range t.Gaps {
		t.Gaps[i].From = clonePointer(t.Gaps[i].From)
		t.Gaps[i].Until = clonePointer(t.Gaps[i].Until)
	}
	return t
}

func (a NativeAttemptTiming) clone() NativeAttemptTiming {
	a.QueuedObserved = clonePointer(a.QueuedObserved)
	a.PodCreated, a.PodScheduled = clonePointer(a.PodCreated), clonePointer(a.PodScheduled)
	a.ControllerStarted, a.ControllerFinished = clonePointer(a.ControllerStarted), clonePointer(a.ControllerFinished)
	a.Containers = slices.Clone(a.Containers)
	for i := range a.Containers {
		c := &a.Containers[i]
		c.CPU = clonePointer(c.CPU)
		c.Started, c.Finished = clonePointer(c.Started), clonePointer(c.Finished)
		c.CommandStarted, c.CommandFinished = clonePointer(c.CommandStarted), clonePointer(c.CommandFinished)
	}
	return a
}
