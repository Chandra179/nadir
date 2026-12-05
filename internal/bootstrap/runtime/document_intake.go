package runtime

import (
	"context"
	"os"

	config "nadir/internal/bootstrap/configuration"
	"nadir/internal/providers/llamaparse"
)

func documentIntake(cfg config.PDFConfig) interface {
	Convert(context.Context, string, []byte) ([]byte, error)
	Check(context.Context) error
} {
	if !cfg.Enabled {
		return nil
	}
	return llamaparse.New(cfg.Addr, os.Getenv(cfg.APIKeyEnv), cfg.RequestTimeout)
}
