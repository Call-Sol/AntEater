package api

import "sync"

// backfillQueue keeps every enqueued wallet. The worker drains it in order.
type backfillQueue struct {
	mu   sync.Mutex
	jobs []backfillJob
	wake chan struct{}
}

func newBackfillQueue() *backfillQueue {
	return &backfillQueue{wake: make(chan struct{}, 1)}
}

func (q *backfillQueue) push(job backfillJob) {
	q.mu.Lock()
	q.jobs = append(q.jobs, job)
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *backfillQueue) pop() (backfillJob, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.jobs) == 0 {
		return backfillJob{}, false
	}
	job := q.jobs[0]
	q.jobs[0] = backfillJob{}
	q.jobs = q.jobs[1:]
	if len(q.jobs) == 0 {
		q.jobs = nil
	}
	return job, true
}

func (q *backfillQueue) len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.jobs)
}
