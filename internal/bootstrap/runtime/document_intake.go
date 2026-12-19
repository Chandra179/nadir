package runtime

import (
	"context"
	"os"

	config "nadir/internal/bootstrap/configuration"
	"nadir/internal/providers/cloudhttp"
	"nadir/internal/providers/llamaparse"
)

func documentIntake(cfg config.PDFConfig, policy cloudhttp.Policy) interface {
	Convert(context.Context, string, []byte) ([]byte, error)
	Check(context.Context) error
} {
	if !cfg.Enabled {
		return nil
	}
	return llamaparse.New(cfg.Addr, os.Getenv(cfg.APIKeyEnv), cfg.RequestTimeout).WithPolicy(policy)
}
