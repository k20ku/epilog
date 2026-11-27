package util

import "sync"

// DeDupQueue is an unbounded FIFO work queue that deduplicates keys.
//   - Add never blocks on the consumer, only on a short-lived mutex.
//   - A key added while it is waiting is queued only once.
//   - A key is never handed to two workers at the same time. If it is added
//     while being processed, it is queued again after Done is called.
//
// Inspired by
// https://github.com/kubernetes/client-go/blob/d827c4c2ef5aaf5bdb3d45fd74fae0bb0f6e3ee2/util/workqueue/queue.go#L190
type DeDupQueue[K comparable] struct {
	mu   sync.Mutex
	cond *sync.Cond

	queue      []K            // order of processing; every element is in dirty and not in processing
	dirty      map[K]struct{} // keys that need processing
	processing map[K]struct{} // keys currently handed out by Get
	shutdown   bool
}

func New[K comparable]() *DeDupQueue[K] {
	q := &DeDupQueue[K]{
		dirty:      make(map[K]struct{}),
		processing: make(map[K]struct{}),
	}
	q.cond = sync.NewCond(&q.mu)
	return q
}

// Add marks key as needing processing. It is ignored after ShutDown.
func (q *DeDupQueue[K]) Add(key K) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.shutdown {
		return
	}
	if _, ok := q.dirty[key]; ok {
		return // already waiting, coalesce
	}
	q.dirty[key] = struct{}{}

	if _, ok := q.processing[key]; ok {
		return // will be queued by Done
	}
	q.queue = append(q.queue, key)
	q.cond.Signal()
}

// Get blocks until a key is available.
// shutdown is true once the queue is shut down and empty; the caller should exit.
// The caller must call Done(key) after processing.
func (q *DeDupQueue[K]) Get() (key K, shutdown bool) {
	q.mu.Lock()
	defer q.mu.Unlock()

	for len(q.queue) == 0 && !q.shutdown {
		q.cond.Wait()
	}
	if len(q.queue) == 0 {
		return key, true // shutting down and drained
	}

	key = q.queue[0]
	var zero K
	q.queue[0] = zero // do not keep the key reachable from the backing array
	q.queue = q.queue[1:]

	q.processing[key] = struct{}{}
	delete(q.dirty, key)
	return key, false
}

// Done marks key as finished. If it was added again while being processed,
// it is queued for another round.
func (q *DeDupQueue[K]) Done(key K) {
	q.mu.Lock()
	defer q.mu.Unlock()

	delete(q.processing, key)
	if _, ok := q.dirty[key]; ok {
		q.queue = append(q.queue, key)
		q.cond.Signal()
	}
}

// Len is for logging and metrics only.
func (q *DeDupQueue[K]) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.queue)
}

// ShutDown ignores new keys. Workers keep receiving the remaining keys,
// then Get returns shutdown=true.
func (q *DeDupQueue[K]) ShutDown() {
	q.mu.Lock()
	q.shutdown = true
	q.mu.Unlock()
	q.cond.Broadcast()
}
