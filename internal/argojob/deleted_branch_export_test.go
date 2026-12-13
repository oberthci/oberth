package argojob

func (e *Executor) RVShutdownForTest() { e.queue.ShutDown(); e.collector.queue.ShutDown() }

func (e *Executor) RVStopRetriesForTest(name string) int {
	return e.queue.NumRequeues(stopQueuePrefix + name)
}
