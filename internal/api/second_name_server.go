package api

import (
	"context"
	"net/http"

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
			status, err := server.Status(ctx)
			if err != nil {
				return nil, huma.Error503ServiceUnavailable("This server's websites or DNS could not be read, so the second name server was not compared. Check that the Sifruno broker and PowerDNS run.")
			}
			return &secondNameServerOutput{Body: SecondNameServerState{Enabled: true, Status: &status}}, nil
		})
}
