package server

import (
	"context"

	"nadir/internal/edge/http"
)

type readinessProbe func(context.Context) (api.ReadinessCheck, error)

type readinessChecks []struct {
	Name     string
	Probe    readinessProbe
	Disabled bool
}

func healthProbe(check func(context.Context) error) readinessProbe {
	if check == nil {
		return nil
	}
	return func(ctx context.Context) (api.ReadinessCheck, error) {
		return api.ReadinessCheck{}, check(ctx)
	}
}

func hostedModel(model, details string, check func(context.Context) error) readinessProbe {
	if check == nil {
		return nil
	}
	if details != "" {
		details += "; "
	}
	details += "hosted model catalog; live requests verify inference capacity"
	return func(ctx context.Context) (api.ReadinessCheck, error) {
		return api.ReadinessCheck{Model: model, Details: details}, check(ctx)
	}
}

// Collect all results so a failing dependency never hides the others.
func (c readinessChecks) check(ctx context.Context) api.ReadinessReport {
	checks := make(map[string]api.ReadinessCheck, len(c))
	ready := true

	for _, dependency := range c {
		result := api.ReadinessCheck{}
		if dependency.Disabled {
			result.Ready = true
			result.Details = "disabled"
		} else if dependency.Probe == nil {
			result.Ready = false
			result.Error = "readiness probe is not configured"
		} else {
			var err error
			result, err = dependency.Probe(ctx)
			result.Ready = err == nil
			if err != nil && result.Error == "" {
				result.Error = err.Error()
			}
		}
		checks[dependency.Name] = result
		if !result.Ready {
			ready = false
		}
	}

	return api.ReadinessReport{Ready: ready, Checks: checks}
}
