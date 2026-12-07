package server

import (
	"context"
	"strings"
	"testing"

	"github.com/impulseframework/impulse/logger"
	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/resource/live"
)

// postgresClient is a resource client of another database than Spanner, which the
// feature flags cannot be read from. Nothing but its type is asked of it.
type postgresClient struct{ resource.Client }

func (postgresClient) DBType() resource.DBType { return resource.PostgresDBType }

// exporter is a log exporter nothing is asked of.
type exporter struct{ logger.Exporter }

// service is a live service nothing is asked of.
type service struct{ live.Service }

// validate is a request validator nothing is asked of.
type validate struct{ resource.ValidatorFunc }

// TestCore holds a Core to answering what its settings gave, to building its security
// headers from the settings' origins, and to reporting from Start the error of the
// feature flags it could not read, with no feature set meanwhile.
func TestCore(t *testing.T) {
	t.Parallel()

	key, err := resource.NewCursorKey("Y3Vyc29yLWtleS1vZi10aGlydHktdHdvLWJ5dGVzLi4=")
	if err != nil {
		t.Fatalf("resource.NewCursorKey() error = %v", err)
	}
	client, check, logs, feed := postgresClient{}, &validate{}, &exporter{}, &service{}
	c := NewCore(&CoreSettings{
		ResourceClient: client,
		CursorKey:      key,
		Validator:      check,
		Live:           feed,
		LogExporter:    logs,
		Version:        "v1.2.3",
		Environment:    "tst",
		ConnectSources: []string{"https://firestore.googleapis.com"},
	})

	if c.ResourceClient() != client {
		t.Error("ResourceClient() is not the settings' client")
	}
	if c.CursorKey() != key {
		t.Error("CursorKey() is not the settings' key")
	}
	if c.Validator() != check {
		t.Error("Validator() is not the settings' validator")
	}
	if c.LiveService() != feed {
		t.Error("LiveService() is not the settings' service")
	}
	if c.LogExporter() != logs {
		t.Error("LogExporter() is not the settings' exporter")
	}
	if c.ServerVersion() != "v1.2.3" || c.ServerEnvironment() != "tst" {
		t.Errorf("ServerVersion(), ServerEnvironment() = %q, %q, want the settings'", c.ServerVersion(), c.ServerEnvironment())
	}
	if got := answer(t, c.SecurityHeaders).Get("Content-Security-Policy"); !strings.Contains(got, "connect-src 'self' https://firestore.googleapis.com;") {
		t.Errorf("SecurityHeaders() set the policy %q, want the settings' origin in connect-src", got)
	}
	if got := answer(t, c.NoCaching).Get("Cache-Control"); got != "no-cache, no-store, must-revalidate" {
		t.Errorf("NoCaching() set Cache-Control %q", got)
	}
	if c.CompressionMiddleware() == nil {
		t.Error("CompressionMiddleware() is nil")
	}
	if c.FeatureSet() != nil {
		t.Errorf("FeatureSet() = %v, want none where the flags could not be read", c.FeatureSet())
	}
	err = c.Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "resource.LoadFeatures()") {
		t.Errorf("Start() error = %v, want the error of the flags it could not read", err)
	}
}
