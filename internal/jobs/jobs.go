// Package jobs runs calls to a plugin's services: retrying the errors a
// plugin marks retryable, and polling a submitted job until it is done.
// Builds use it for generator jobs and tests for judge jobs.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Options configures retries and polling.
type Options struct {
	// PollInterval is the first wait between polls of a job; it doubles up to
	// MaxPollInterval unless the service asks for a specific wait.
	PollInterval    time.Duration
	MaxPollInterval time.Duration

	// Timeout bounds how long one job is polled. A job that runs out stays
	// recorded in the state, and the next run resumes it.
	Timeout time.Duration

	// Retries is how many times a retryable error is retried, and RetryDelay
	// the first wait between tries.
	Retries    int
	RetryDelay time.Duration

	// Progress reports retries, one line at a time.
	Progress func(line string)
}

// Defaults fills unset options.
func (o *Options) Defaults() {
	if o.PollInterval == 0 {
		o.PollInterval = 2 * time.Second
	}
	if o.MaxPollInterval == 0 {
		o.MaxPollInterval = 15 * time.Second
	}
	if o.Timeout == 0 {
		o.Timeout = 30 * time.Minute
	}
	if o.Retries == 0 {
		o.Retries = 3
	}
	if o.RetryDelay == 0 {
		o.RetryDelay = time.Second
	}
	if o.Progress == nil {
		o.Progress = func(string) {}
	}
}

// Retryable is implemented by errors that may succeed when tried again.
type Retryable interface {
	Retryable() bool
	RetryAfter() time.Duration
}

// Ended is implemented by errors from a poll that can report the job is over
// without a result: refused, failed or unknown to the service. Polling it
// again cannot succeed; only a new submission can.
type Ended interface {
	JobEnded() bool
}

// IsEnded reports whether err says the job is over.
func IsEnded(err error) bool {
	var ended Ended
	return errors.As(err, &ended) && ended.JobEnded()
}

// Retry runs fn, retrying errors marked retryable.
func Retry(ctx context.Context, o Options, fn func() error) error {
	delay := o.RetryDelay

	for attempt := 0; ; attempt++ {
		err := fn()

		var retryable Retryable
		if err == nil || attempt >= o.Retries || !errors.As(err, &retryable) || !retryable.Retryable() {
			return err
		}

		wait := delay
		if after := retryable.RetryAfter(); after > 0 {
			wait = after
		}
		o.Progress(fmt.Sprintf("retrying in %s: %v", wait, err))

		if err := Sleep(ctx, wait); err != nil {
			return err
		}
		delay *= 2
	}
}

// TimeoutError is a job that did not finish within the timeout. It stays
// recorded in the state, and the next run resumes it.
type TimeoutError struct {
	Job   string
	After time.Duration
}

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("job %s did not finish within %s; it stays recorded in the state, and the next run resumes it", e.Job, e.After)
}

// Wait polls a job until poll reports it done, waiting as the service asks
// (pollAfter) or with a doubling interval. Each poll is retried like Retry.
func Wait(ctx context.Context, o Options, job string, poll func() (done bool, pollAfter time.Duration, err error)) error {
	deadline := time.Now().Add(o.Timeout)
	interval := o.PollInterval

	for {
		var done bool
		var pollAfter time.Duration
		err := Retry(ctx, o, func() (err error) {
			done, pollAfter, err = poll()
			return err
		})
		if err != nil {
			return err
		}
		if done {
			return nil
		}

		if time.Now().After(deadline) {
			return &TimeoutError{Job: job, After: o.Timeout}
		}

		wait := interval
		if pollAfter > 0 {
			wait = pollAfter
		} else {
			interval = min(interval*2, o.MaxPollInterval)
		}

		if err := Sleep(ctx, wait); err != nil {
			return err
		}
	}
}

// Sleep waits for d, or until ctx is done.
func Sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
