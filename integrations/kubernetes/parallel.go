package kubernetes

import (
	"context"

	"golang.org/x/sync/errgroup"
)

// Parallel runs one independent set of Kubernetes operations. Stop scheduling
// after a failure, but let in-flight writes finish their own verification.
func Parallel(ctx context.Context, count int, run func(int) error) error {
	group, pending := errgroup.WithContext(ctx)
	group.SetLimit(4)
	for i := range count {
		if pending.Err() != nil {
			break
		}
		group.Go(func() error {
			if err := pending.Err(); err != nil {
				return err
			}
			return run(i)
		})
	}
	if err := group.Wait(); err != nil {
		return err
	}
	return ctx.Err()
}
