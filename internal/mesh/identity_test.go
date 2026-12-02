package mesh

import (
	"context"
	"testing"

	"google.golang.org/grpc"
)

func TestBootstrapFromEnv_Stage0ReturnsNoopHolder(t *testing.T) {
	t.Setenv("MESH_IDENTITY_INBOUND_ENABLED", "false")
	t.Setenv("MESH_IDENTITY_OUTBOUND_ENABLED", "false")
	t.Setenv("MESH_IDENTITY_AUDIENCE", "")

	h, err := BootstrapFromEnv(context.Background(), ServiceGoConvert)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if h == nil {
		t.Fatal("expected non-nil holder")
	}
	if !h.IsNoop() {
		t.Fatal("expected a noop holder at stage 0")
	}
	if h.InboundEnabled() {
		t.Fatal("expected inbound disabled at stage 0")
	}
	if h.OutboundEnabled() {
		t.Fatal("expected outbound disabled at stage 0")
	}
	if err := h.Close(); err != nil {
		t.Fatalf("unexpected close error: %v", err)
	}
}

func TestConfigFromEnvWithAudience_DefaultsWhenUnset(t *testing.T) {
	t.Setenv("MESH_IDENTITY_AUDIENCE", "")

	cfg := ConfigFromEnvWithAudience(ServiceGoConvert)
	if cfg.Audience != ServiceGoConvert {
		t.Fatalf("expected default audience %q, got %q", ServiceGoConvert, cfg.Audience)
	}
}

func TestConfigFromEnvWithAudience_KeepsExplicitValue(t *testing.T) {
	t.Setenv("MESH_IDENTITY_AUDIENCE", "SomeOtherService")

	cfg := ConfigFromEnvWithAudience(ServiceGoConvert)
	if cfg.Audience != "SomeOtherService" {
		t.Fatalf("expected explicit audience to be preserved, got %q", cfg.Audience)
	}
}

func TestMustAudience_RequiresAudienceWhenInboundEnabled(t *testing.T) {
	cfg := Config{InboundEnabled: true}
	if err := MustAudience(cfg); err == nil {
		t.Fatal("expected error when inbound is enabled with no audience")
	}

	cfg.Audience = ServiceGoConvert
	if err := MustAudience(cfg); err != nil {
		t.Fatalf("unexpected error once audience is set: %v", err)
	}
}

func TestExtraServiceIDs_ContainsGoConvertService(t *testing.T) {
	found := false
	for _, id := range ExtraServiceIDs {
		if id == ServiceGoConvert {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected ExtraServiceIDs to contain %q, got %v", ServiceGoConvert, ExtraServiceIDs)
	}
}

func TestUnaryServerInterceptor_NoopHolderInvokesHandler(t *testing.T) {
	h, err := BootstrapFromEnv(context.Background(), ServiceGoConvert)
	if err != nil {
		t.Fatalf("unexpected bootstrap error: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })

	called := false
	handler := func(ctx context.Context, req any) (any, error) {
		called = true
		return "ok", nil
	}

	interceptor := UnaryServerInterceptor(h)
	resp, err := interceptor(context.Background(), nil, &grpc.UnaryServerInfo{FullMethod: "/test.Service/Method"}, handler)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !called {
		t.Fatal("expected handler to be invoked")
	}
	if resp != "ok" {
		t.Fatalf("unexpected response: %v", resp)
	}
}

func TestCloseQuietly_NilHolderIsSafe(t *testing.T) {
	CloseQuietly(nil)
}

func TestServiceGoConvertConstant(t *testing.T) {
	if ServiceGoConvert != "GoConvertService" {
		t.Fatalf("expected ServiceGoConvert to be %q, got %q", "GoConvertService", ServiceGoConvert)
	}
}
