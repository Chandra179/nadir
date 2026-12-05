package runtime

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/http/httptest"
	"testing"
	"time"

	config "nadir/internal/bootstrap/configuration"

	qdrant "github.com/qdrant/go-client/qdrant"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type qdrantHealthServer struct {
	qdrant.UnimplementedQdrantServer
}

func (qdrantHealthServer) HealthCheck(ctx context.Context, _ *qdrant.HealthCheckRequest) (*qdrant.HealthCheckReply, error) {
	keys := metadata.ValueFromIncomingContext(ctx, "api-key")
	if len(keys) != 1 || keys[0] != "test-database-key" {
		return nil, status.Error(codes.Unauthenticated, "invalid database key")
	}
	return &qdrant.HealthCheckReply{}, nil
}

func TestHostedQdrantUsesTLSAndDatabaseKey(t *testing.T) {
	grpcServer := grpc.NewServer()
	qdrant.RegisterQdrantServer(grpcServer, qdrantHealthServer{})
	server := httptest.NewUnstartedServer(grpcServer)
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	defer grpcServer.Stop()

	for _, tc := range []struct {
		name string
		key  string
		want codes.Code
	}{
		{"valid key", "test-database-key", codes.OK},
		{"rejected key", "wrong-key", codes.Unauthenticated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("QDRANT_API_KEY", tc.key)
			clientConfig, err := qdrantClientConfig(config.QdrantConfig{URL: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			roots := x509.NewCertPool()
			roots.AddCert(server.Certificate())
			clientConfig.TLSConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}
			client, err := qdrant.NewGrpcClient(clientConfig)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_, err = client.Qdrant().HealthCheck(ctx, &qdrant.HealthCheckRequest{})
			if status.Code(err) != tc.want {
				t.Fatalf("health check error = %v, want code %v", err, tc.want)
			}
		})
	}
}
