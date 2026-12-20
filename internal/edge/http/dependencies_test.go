package api

import "testing"

func TestNewDependenciesBuildsHandlers(t *testing.T) {
	d := NewDependencies(DependenciesConfig{})
	if d.turns == nil || d.hist == nil {
		t.Fatal("composition root did not construct feature transports")
	}
}
