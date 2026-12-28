// Package worker runs a bounded fan-out over jobs of any type. It never aborts
// on single-job failures — the handler reports a failure in its result.
package worker

import (
	"context"
	"sync"
)

// Run executes handler for every job with at most workers concurrent goroutines.
// It streams every result to onResult in the order jobs complete.
func Run[Job, Result any](ctx context.Context, jobs []Job, workers int, handler func(context.Context, Job) Result, onResult func(Result)) {
	if workers < 1 {
		workers = 1
	}
	jobCh := make(chan Job)
	resCh := make(chan Result)

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobCh {
				select {
				case <-ctx.Done():
					return
				default:
				}
				resCh <- handler(ctx, job)
			}
		}()
	}

	go func() {
		defer close(jobCh)
		for _, j := range jobs {
			select {
			case <-ctx.Done():
				return
			case jobCh <- j:
			}
		}
	}()

	go func() {
		wg.Wait()
		close(resCh)
	}()

	for r := range resCh {
		onResult(r)
	}
}
