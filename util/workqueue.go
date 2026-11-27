package util

import "sync"

// WorkQueue is the common shape of all queues here.
// It is a subset of workqueue.TypedInterface in client-go, so either
// implementation (or client-go's own) can be swapped in without changing callers.
type WorkQueue[T any] interface {
	Add(item T)
	Get() (item T, shutdown bool)
	Done(item T)
	Len() int
	ShutDown()
}

// FIFOQueue is an unbounded FIFO queue without deduplication.
// Add never blocks on the consumer, only on a short-lived mutex.
type FIFOQueue[T any] struct {
	mu       sync.Mutex
	cond     *sync.Cond
	items    []T
	shutdown bool
}

func NewFIFOQueue[T any]() *FIFOQueue[T] {
	q := &FIFOQueue[T]{}
	q.cond = sync.NewCond(&q.mu)
	return q
}

// Add appends an item. It is ignored after ShutDown.
func (q *FIFOQueue[T]) Add(item T) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.shutdown {
		return
	}
	q.items = append(q.items, item)
	q.cond.Signal()
}

// Get blocks until an item is available.
// shutdown is true once the queue is shut down and drained.
func (q *FIFOQueue[T]) Get() (item T, shutdown bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.items) == 0 && !q.shutdown {
		q.cond.Wait()
	}
	if len(q.items) == 0 {
		return item, true
	}
	item = q.items[0]
	var zero T
	q.items[0] = zero // do not keep the item reachable from the backing array
	q.items = q.items[1:]
	return item, false
}

// Done is a no-op. It exists only to satisfy WorkQueue,
// because a plain FIFOQueue does not track in-flight items.
func (q *FIFOQueue[T]) Done(item T) {}

// Len is for logging and metrics only.
func (q *FIFOQueue[T]) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}

// ShutDown ignores new items. Consumers receive the remaining items,
// then Get returns shutdown=true.
func (q *FIFOQueue[T]) ShutDown() {
	q.mu.Lock()
	q.shutdown = true
	q.mu.Unlock()
	q.cond.Broadcast()
}

var (
	_ WorkQueue[string] = (*FIFOQueue[string])(nil)
	_ WorkQueue[string] = (*DeDupQueue[string])(nil) // the deduplicating queue
)
