// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package clusteragent

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"k8s.io/client-go/rest"

	"github.com/openriti-platform/openriti/internal/cluster-agent/messaging"
)

// Backend types supported by the router.
const (
	backendKubernetes = "kubernetes"
	backendHTTP       = "http"
)

// RouteConfig represents the configuration for a backend route
type RouteConfig struct {
	Name               string
	Endpoint           string
	Auth               AuthConfig
	InsecureSkipVerify bool // Skip TLS certificate verification (development/internal services only)
}

// AuthConfig represents authentication configuration for a route
type AuthConfig struct {
	Type     string // "serviceaccount", "bearer", "basic", "none"
	Token    string
	Username string
	Password string
}

// Route represents a configured backend service route. This is used to route requests to different backend services.
type Route struct {
	Name      string
	Backend   string // "kubernetes", "http", "https"
	Endpoint  string
	Auth      AuthConfig
	Transport http.RoundTripper
}

// Router routes HTTP tunnel requests to different backend services
type Router struct {
	routes    map[string]*Route
	k8sConfig *rest.Config
	logger    *slog.Logger
}

// NewRouter creates a new router with configured routes
func NewRouter(k8sConfig *rest.Config, routeConfigs []RouteConfig, logger *slog.Logger) (*Router, error) {
	router := &Router{
		routes:    make(map[string]*Route),
		k8sConfig: k8sConfig,
		logger:    logger.With("component", "router"),
	}

	// Add default k8s route using agent's ServiceAccount
	k8sRoute, err := createK8sRoute(k8sConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create k8s route: %w", err)
	}
	router.routes["k8s"] = k8sRoute

	logger.Info("registered default k8s route",
		"endpoint", k8sConfig.Host,
		"auth", "serviceaccount",
	)

	// Add configured routes. This has been added to allow the agent to route requests to external services.
	for _, cfg := range routeConfigs {
		route := createRoute(cfg)
		router.routes[cfg.Name] = route
		logger.Info("registered route",
			"name", cfg.Name,
			"endpoint", cfg.Endpoint,
			"auth", cfg.Auth.Type,
		)
	}

	return router, nil
}

// Route routes an HTTP tunnel request to the appropriate backend service.
// ctx bounds the whole backend exchange, including reading the response body.
func (r *Router) Route(ctx context.Context, req *messaging.HTTPTunnelRequest) *messaging.HTTPTunnelResponse {
	logger := r.logger
	if req.GatewayRequestID != "" {
		logger = r.logger.With("requestId", req.GatewayRequestID)
	}

	route, exists := r.routes[req.Target]
	if !exists {
		logger.Warn("unknown target requested",
			"target", req.Target,
			"availableTargets", r.getAvailableTargets(),
		)
		return messaging.NewHTTPTunnelErrorResponse(req, http.StatusNotFound,
			fmt.Sprintf("unknown target: %s", req.Target))
	}

	targetURL, err := buildTargetURL(route.Endpoint, req.Path, req.Query)
	if err != nil {
		logger.Error("invalid route endpoint",
			"target", req.Target,
			"error", err,
		)
		return messaging.NewHTTPTunnelErrorResponse(req, http.StatusInternalServerError,
			fmt.Sprintf("failed to build target URL: %v", err))
	}

	logger.Info("agent routing request to backend",
		"target", req.Target,
		"method", req.Method,
		"path", req.Path,
		"url", targetURL.Redacted(),
	)

	// Create HTTP request
	httpReq, err := http.NewRequestWithContext(ctx, req.Method, targetURL.String(), bytes.NewReader(req.Body))
	if err != nil {
		return messaging.NewHTTPTunnelErrorResponse(req, http.StatusInternalServerError,
			fmt.Sprintf("failed to create request: %v", err))
	}
	// Use the structured URL as-is so the backend gets exactly the path that
	// was validated, independent of how the string form would re-parse.
	httpReq.URL = targetURL

	httpReq.Header = req.Headers

	// Strip any client-supplied Authorization header for k8s requests. The
	// transport returned by rest.TransportFor only injects the agent's
	// ServiceAccount token when no Authorization header is already set, so
	// leaving a client token here would defeat the intended auth model.
	if route.Backend == backendKubernetes {
		httpReq.Header.Del("Authorization")
	}

	route.applyAuth(httpReq)

	resp, err := route.Transport.RoundTrip(httpReq)
	if err != nil {
		logger.Error("backend request failed",
			"target", req.Target,
			"url", targetURL.Redacted(),
			"error", err,
		)
		return messaging.NewHTTPTunnelErrorResponse(req, http.StatusBadGateway,
			fmt.Sprintf("backend request failed: %v", err))
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		logger.Error("failed to read response body",
			"target", req.Target,
			"error", err,
		)
		return messaging.NewHTTPTunnelErrorResponse(req, http.StatusBadGateway,
			fmt.Sprintf("failed to read response: %v", err))
	}

	logger.Info("agent request completed",
		"target", req.Target,
		"statusCode", resp.StatusCode,
		"bodySize", len(body),
	)

	return messaging.NewHTTPTunnelSuccessResponse(req, resp.StatusCode, resp.Header, body)
}

// buildTargetURL joins a tunnel request's path and query onto a route endpoint.
//
// path is the decoded path that the gateway validated. It is set as URL.Path
// instead of being concatenated into a string and parsed again, so characters
// such as '%', '?' and '#' stay literal path characters and are percent-encoded
// on the wire. rawQuery is already encoded and is used verbatim. Any base path
// on the endpoint is kept as a prefix.
func buildTargetURL(endpoint, path, rawQuery string) (*url.URL, error) {
	base, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("invalid endpoint: %w", err)
	}
	if base.Scheme == "" || base.Host == "" {
		return nil, fmt.Errorf("invalid endpoint %q: scheme and host are required", base.Redacted())
	}

	target := *base
	target.Path = strings.TrimSuffix(base.Path, "/") + path
	target.RawPath = ""
	if base.RawPath != "" {
		// Keep the endpoint's own encoding (for example %2F) for the base part.
		target.RawPath = strings.TrimSuffix(base.EscapedPath(), "/") + (&url.URL{Path: path}).EscapedPath()
	}
	target.RawQuery = rawQuery
	target.ForceQuery = false
	target.Fragment = ""
	target.RawFragment = ""
	return &target, nil
}

func (r *Router) getAvailableTargets() []string {
	targets := make([]string, 0, len(r.routes))
	for name := range r.routes {
		targets = append(targets, name)
	}
	return targets
}

func createK8sRoute(config *rest.Config) (*Route, error) {
	transport, err := rest.TransportFor(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create k8s transport: %w", err)
	}

	return &Route{
		Name:      "k8s",
		Backend:   backendKubernetes,
		Endpoint:  config.Host,
		Transport: transport,
	}, nil
}

// createRoute creates a route from configuration
func createRoute(cfg RouteConfig) *Route {
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: cfg.InsecureSkipVerify, //nolint:gosec // Controlled by explicit config flag
		},
	}

	return &Route{
		Name:      cfg.Name,
		Backend:   backendHTTP,
		Endpoint:  cfg.Endpoint,
		Auth:      cfg.Auth,
		Transport: transport,
	}
}

// applyAuth applies authentication to an HTTP request
func (r *Route) applyAuth(req *http.Request) {
	switch r.Auth.Type {
	case "serviceaccount", "bearer":
		if r.Auth.Token != "" {
			req.Header.Set("Authorization", "Bearer "+r.Auth.Token)
		}
	case "basic":
		if r.Auth.Username != "" && r.Auth.Password != "" {
			req.SetBasicAuth(r.Auth.Username, r.Auth.Password)
		}
	case "none":
		// No authentication
	}
}
