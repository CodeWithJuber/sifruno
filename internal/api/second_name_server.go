package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"sifruno/internal/alerts"
	"sifruno/internal/dnssecond"
)

// NameServerAt is a name server's name and the address it has to lead to.
type NameServerAt struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

// SecondNameServerState is the second name server as Server health shows it;
// Enabled is false, and Status absent, where the server has none.
type SecondNameServerState struct {
	Enabled bool               `json:"enabled"`
	Status  *dnssecond.Reading `json:"status,omitempty"`
}

type secondNameServerOutput struct{ Body SecondNameServerState }

func registerSecondNameServer(api huma.API, server alerts.SecondNameServer) {
	huma.Register(api, huma.Operation{OperationID: "get-second-name-server", Method: http.MethodGet, Path: "/api/v1/second-name-server", Summary: "Whether the second name server answers with this server's zones"},
		func(ctx context.Context, _ *struct{}) (*secondNameServerOutput, error) {
			if server == nil {
				return &secondNameServerOutput{}, nil
			}
			// The loopback listener gives up on an answer after 10 seconds.
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			status, err := server.Status(ctx)
			if errors.Is(err, dnssecond.ErrReading) {
				return nil, huma.Error503ServiceUnavailable("The second name server is still being compared. This page asks again by itself.")
			}
			if err != nil {
				return nil, huma.Error503ServiceUnavailable("This server's websites or DNS could not be read, so the second name server was not compared. Check that the Sifruno broker and PowerDNS run, and that the second server answers quickly.")
			}
			return &secondNameServerOutput{Body: SecondNameServerState{Enabled: true, Status: &status}}, nil
		})
}
