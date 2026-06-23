package gatherers

import "context"

// Gatherer is a generic interface for collecting resources of type T
type Gatherer[T any] interface {
	Gather(ctx context.Context) ([]T, error)
}
