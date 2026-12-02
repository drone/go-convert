// Package mesh wires Harness SPIRE mesh identity into go-convert.
//
// go-convert is onboarded as an inbound-only (server/callee) participant: it accepts calls
// from PipelineService and CIManager over gRPC and validates the X-Harness-Identity header
// they stamp via io.harness.grpc.auth.MeshClientInterceptor. go-convert makes no outbound
// calls to other Harness services, so outbound stamping is intentionally not wired up.
//
// The service has no pre-existing authentication (no HMAC, no JWT, no service secret), so
// there is no legacy auth path to fall back to. See UnaryServerInterceptor / StreamServerInterceptor.
package mesh

import (
	"context"
	"fmt"
	"log/slog"

	sdk "git0.harness.io/l7B_kbSEQD2wjrM7PShm5w/PROD/Harness_Commons/go-sdk/mesh"
	"google.golang.org/grpc"
)

// ServiceGoConvert is AuthorizationServiceHeader.GO_CONVERT_SERVICE.getServiceId() ("GoConvertService").
// It is not in the Go SDK's built-in KnownServiceIDs, so it must be registered via ExtraServiceIDs.
const ServiceGoConvert = "GoConvertService"

// ExtraServiceIDs extends the SPIFFE -> service-ID allow-list for IDs not yet in go-sdk's
// built-in KnownServiceIDs. go-convert registers its own audience here so that, if it is
// ever also called with mesh identity by another service that mints for "GoConvertService",
// the SDK's self-identity resolution recognizes it.
var ExtraServiceIDs = []string{ServiceGoConvert}

// Holder is the process-wide mesh identity handle.
type Holder = sdk.Holder

// Config is mesh identity configuration (MESH_IDENTITY_* / SPIFFE_ENDPOINT_SOCKET).
type Config = sdk.Config

// Principal is the authenticated mesh principal placed on the request/RPC context.
type Principal = sdk.Principal

// BootstrapOptions mirrors sdk.BootstrapOptions.
type BootstrapOptions = sdk.BootstrapOptions

// ConfigFromEnvWithAudience loads MESH_IDENTITY_* / SPIFFE_ENDPOINT_SOCKET from the
// environment and applies defaultAudience when MESH_IDENTITY_AUDIENCE is unset.
func ConfigFromEnvWithAudience(defaultAudience string) Config {
	cfg := sdk.ConfigFromEnv()
	if cfg.Audience == "" {
		cfg.Audience = defaultAudience
	}
	return cfg
}

// MustAudience validates cfg, wrapping the error with a mesh-identity prefix.
func MustAudience(cfg Config) error {
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("mesh identity config: %w", err)
	}
	return nil
}

// BootstrapFromEnv loads MESH_IDENTITY_* / SPIFFE_ENDPOINT_SOCKET, applies defaultAudience
// when MESH_IDENTITY_AUDIENCE is unset, validates, and connects to the Workload API.
//
// At Stage 0 (both MESH_IDENTITY_INBOUND_ENABLED and MESH_IDENTITY_OUTBOUND_ENABLED are
// false/unset) it returns a noop holder without touching the SPIFFE socket, so go-convert
// behaves exactly as it does today.
func BootstrapFromEnv(ctx context.Context, defaultAudience string) (*Holder, error) {
	cfg := ConfigFromEnvWithAudience(defaultAudience)
	if err := MustAudience(cfg); err != nil {
		return nil, err
	}
	return sdk.Bootstrap(ctx, cfg, &BootstrapOptions{ExtraServiceIDs: ExtraServiceIDs})
}

// UnaryServerInterceptor validates X-Harness-Identity on inbound unary RPCs.
//
// The GRPCFallbackAuth is intentionally nil: go-convert has no pre-existing gRPC
// authentication to fall back to. At Stage 0 / inbound disabled this is a no-op
// pass-through (today's behavior, unauthenticated). Once MESH_IDENTITY_INBOUND_ENABLED=true,
// a present-but-invalid header is rejected with codes.Unauthenticated rather than silently
// let through, and a request with no header at all still passes through unauthenticated
// (unless MESH_IDENTITY_REJECT_AUTH_WITHOUT_MESH_HEADER=true, reserved for a later hardening stage).
func UnaryServerInterceptor(h *Holder) grpc.UnaryServerInterceptor {
	return sdk.UnaryServerInterceptor(h, nil)
}

// StreamServerInterceptor validates X-Harness-Identity on inbound streaming RPCs.
// Registered defensively: every RPC in go_convert_service.proto is currently unary.
// See UnaryServerInterceptor for the nil-fallback rationale.
func StreamServerInterceptor(h *Holder) grpc.StreamServerInterceptor {
	return sdk.StreamServerInterceptor(h, nil)
}

// CloseQuietly closes h and logs close failures, so callers can defer it during shutdown
// without checking the error at every call site.
func CloseQuietly(h *Holder) {
	if h == nil {
		return
	}
	if err := h.Close(); err != nil {
		slog.Error("failed to close mesh identity holder", "err", err)
	}
}
