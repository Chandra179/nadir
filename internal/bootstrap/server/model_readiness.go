package server

import (
	"context"

	"nadir/internal/bootstrap/readiness"
)

func hostedModel(model, details string, check func(context.Context) error) readiness.Probe {
	if check == nil {
		return nil
	}
	if details != "" {
		details += "; "
	}
	details += "hosted model catalog; live requests verify inference capacity"
	return func(ctx context.Context) (readiness.Check, error) {
		return readiness.Check{Model: model, Details: details}, check(ctx)
	}
}
