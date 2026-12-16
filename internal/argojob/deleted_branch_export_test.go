package argojob

func (e *Executor) RVShutdownForTest() { e.Shutdown() }

func (e *Executor) RVStopRetriesForTest(name string) int {
	return e.queue.NumRequeues(stopQueuePrefix + name)
}
