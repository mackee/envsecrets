package googlesecretmanager_test

import (
	"context"
	"net"
	"os"
	"testing"

	secretmanager "cloud.google.com/go/secretmanager/apiv1"
	"cloud.google.com/go/secretmanager/apiv1/secretmanagerpb"
	"github.com/mackee/envsecrets"
	"github.com/mackee/envsecrets/googlesecretmanager"
	"google.golang.org/api/option"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

type fakeServer struct {
	secretmanagerpb.UnimplementedSecretManagerServiceServer
}

func (*fakeServer) AccessSecretVersion(_ context.Context, req *secretmanagerpb.AccessSecretVersionRequest) (*secretmanagerpb.AccessSecretVersionResponse, error) {
	data, ok := map[string]string{
		"projects/p/secrets/single/versions/1": "plain",
		"projects/p/secrets/nested/versions/1": `{"key1":"value1"}`,
	}[req.Name]
	if !ok {
		return nil, status.Error(codes.NotFound, req.Name)
	}
	return &secretmanagerpb.AccessSecretVersionResponse{
		Name:    req.Name,
		Payload: &secretmanagerpb.SecretPayload{Data: []byte(data)},
	}, nil
}

func TestLoad(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	secretmanagerpb.RegisterSecretManagerServiceServer(srv, &fakeServer{})
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	t.Setenv("SINGLE", "secretfrom:google_secretmanager:projects/p/secrets/single/versions/1")
	t.Setenv("NESTED", "secretfrom:google_secretmanager:projects/p/secrets/nested/versions/1.key1")

	resolver := googlesecretmanager.NewResolver(googlesecretmanager.WithClient(
		func(ctx context.Context) (*secretmanager.Client, error) {
			return secretmanager.NewClient(ctx,
				option.WithEndpoint(lis.Addr().String()),
				option.WithoutAuthentication(),
				option.WithGRPCDialOption(grpc.WithTransportCredentials(insecure.NewCredentials())),
			)
		},
	))
	if err := envsecrets.NewLoader(envsecrets.WithResolver(resolver)).Load(t.Context()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for k, want := range map[string]string{"SINGLE": "plain", "NESTED": "value1"} {
		if got := os.Getenv(k); got != want {
			t.Errorf("%s: got %q, want %q", k, got, want)
		}
	}
}
