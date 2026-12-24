// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	apidiscoveryv2 "k8s.io/api/apidiscovery/v2"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/validate/content"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8sdiscovery "k8s.io/client-go/discovery"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// ProxyClient is a Kubernetes client that communicates through the cluster gateway HTTP proxy
// It implements the controller-runtime client.Client interface
type ProxyClient struct {
	gatewayURL  string
	planeType   string
	planeID     string
	crNamespace string
	crName      string
	httpClient  *http.Client
	scheme      *runtime.Scheme
}

// APIResourceMapping identifies a served Kubernetes resource and its scope.
type APIResourceMapping struct {
	GVK        schema.GroupVersionKind
	GVR        schema.GroupVersionResource
	Namespaced bool
}

// NewProxyClient creates a new proxy client for accessing a data plane or workflow plane through the cluster gateway
// planeIdentifier format: "planeType/planeID" (e.g., "dataplane/prod-cluster")
func NewProxyClient(gatewayURL, planeIdentifier string, crNamespace, crName string, tlsConfig *ProxyTLSConfig) (client.Client, error) {
	if gatewayURL == "" {
		return nil, fmt.Errorf("gatewayURL is required")
	}
	if planeIdentifier == "" {
		return nil, fmt.Errorf("planeIdentifier is required")
	}
	if crName == "" {
		return nil, fmt.Errorf("crName is required")
	}

	// Parse planeIdentifier: "planeType/planeID"
	parts := strings.Split(planeIdentifier, "/")
	if len(parts) != 2 {
		return nil, fmt.Errorf("invalid planeIdentifier format: expected 'planeType/planeID', got '%s'", planeIdentifier)
	}
	planeType := parts[0]
	planeID := parts[1]

	// Configure TLS for the HTTP client
	tlsCfg, err := buildProxyTLSConfig(tlsConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to build TLS config: %w", err)
	}

	return &ProxyClient{
		gatewayURL:  strings.TrimSuffix(gatewayURL, "/"),
		planeType:   planeType,
		planeID:     planeID,
		crNamespace: crNamespace,
		crName:      crName,
		httpClient: &http.Client{
			Transport: &http.Transport{
				TLSClientConfig: tlsCfg,
			},
		},
		scheme: scheme.Scheme,
	}, nil
}

// buildProxyURL constructs the proxy URL in the new 6-part format:
// /api/proxy/{planeType}/{planeID}/{namespace}/{crName}/{target}/{path}
func (pc *ProxyClient) buildProxyURL(apiPath string) string {
	// URL-encode path components to handle special characters
	encodedPlaneType := url.PathEscape(pc.planeType)
	encodedPlaneID := url.PathEscape(pc.planeID)
	encodedNamespace := url.PathEscape(pc.crNamespace)
	encodedCRName := url.PathEscape(pc.crName)

	// Target is always "k8s" for Kubernetes API requests
	// The full format is: /api/proxy/{planeType}/{planeID}/{namespace}/{crName}/{target}/{path}
	// Where {path} is the Kubernetes API path (e.g., /api/v1/namespaces/...)
	return fmt.Sprintf("%s/api/proxy/%s/%s/%s/%s/k8s%s",
		pc.gatewayURL, encodedPlaneType, encodedPlaneID, encodedNamespace, encodedCRName, apiPath)
}

// Get retrieves an object from the data plane Kubernetes API via the cluster gateway
func (pc *ProxyClient) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	gvk, err := getGVK(obj, pc.scheme)
	if err != nil {
		return err
	}

	apiPath, err := pc.buildGetPath(gvk, key.Namespace, key.Name)
	if err != nil {
		return err
	}

	proxyURL := pc.buildProxyURL(apiPath)

	req, err := http.NewRequestWithContext(ctx, "GET", proxyURL, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := pc.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("proxy request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return pc.handleErrorResponse(resp, gvk, key.Name)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response: %w", err)
	}

	if err := json.Unmarshal(body, obj); err != nil {
		return fmt.Errorf("failed to decode response: %w", err)
	}

	return nil
}

// List retrieves a list of objects from the data plane Kubernetes API via the cluster gateway
func (pc *ProxyClient) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	listOpts := &client.ListOptions{}
	for _, opt := range opts {
		opt.ApplyToList(listOpts)
	}

	gvk, err := getGVKForList(list, pc.scheme)
	if err != nil {
		return err
	}

	mapping := APIResourceMapping{
		GVK:        gvk,
		GVR:        schema.GroupVersionResource{Group: gvk.Group, Version: gvk.Version, Resource: pluralizeKind(gvk.Kind)},
		Namespaced: isNamespaced(gvk),
	}
	return pc.listWithResourceMapping(ctx, list, mapping, listOpts)
}

// ListWithResourceMapping lists objects using a resource mapping obtained from API discovery.
func (pc *ProxyClient) ListWithResourceMapping(ctx context.Context, list client.ObjectList, mapping APIResourceMapping, opts ...client.ListOption) error {
	listOpts := &client.ListOptions{}
	for _, opt := range opts {
		opt.ApplyToList(listOpts)
	}

	listGVK, err := getGVKForList(list, pc.scheme)
	if err != nil {
		return err
	}
	if listGVK != mapping.GVK {
		return fmt.Errorf("list GVK %s does not match resource mapping GVK %s", listGVK, mapping.GVK)
	}
	return pc.listWithResourceMapping(ctx, list, mapping, listOpts)
}

func (pc *ProxyClient) listWithResourceMapping(ctx context.Context, list client.ObjectList, mapping APIResourceMapping, listOpts *client.ListOptions) error {
	apiPath, err := pc.buildListPathForMapping(mapping, listOpts.Namespace)
	if err != nil {
		return err
	}

	queryParams := pc.buildListQueryParams(listOpts)

	proxyURL := pc.buildProxyURL(apiPath)
	if queryParams != "" {
		proxyURL += "?" + queryParams
	}

	req, err := http.NewRequestWithContext(ctx, "GET", proxyURL, nil)
	if err != nil {
		return fmt.Errorf("failed to create list request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := pc.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("proxy list request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return pc.handleErrorResponse(resp, mapping.GVK, "")
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read list response: %w", err)
	}

	if err := json.Unmarshal(body, list); err != nil {
		return fmt.Errorf("failed to decode list response: %w", err)
	}

	return nil
}

// FindAlternativeResource discovers a served version of the requested GroupKind.
// It prefers the requested version if it still serves the kind and returns
// no mapping if no served version exposes the kind.
func (pc *ProxyClient) FindAlternativeResource(ctx context.Context, requested schema.GroupVersionKind) (APIResourceMapping, bool, error) {
	if requested.Group == "" {
		return pc.findCoreResourceMapping(ctx, requested)
	}
	if err := validatePathSegments(requested, "", "", ""); err != nil {
		return APIResourceMapping{}, false, err
	}
	return pc.findNamedResourceMapping(ctx, requested)
}

func (pc *ProxyClient) findNamedResourceMapping(ctx context.Context, requested schema.GroupVersionKind) (APIResourceMapping, bool, error) {
	orderedVersions, err := pc.discoverNamedVersions(ctx, requested)
	if err != nil || orderedVersions == nil {
		return APIResourceMapping{}, false, err
	}

	// Probe the recorded version first, then the preferred and remaining versions.
	// Keep a 404 from an advertised version unresolved: the version list may have
	// changed between group and resource discovery.
	probeOrder := make([]string, 0, len(orderedVersions)+1)
	probeOrder = append(probeOrder, requested.Version)
	for _, version := range orderedVersions {
		if version != requested.Version {
			probeOrder = append(probeOrder, version)
		}
	}

	var staleVersions []string
	var discoveryErr error
	for _, version := range probeOrder {
		mapping, found, stale, err := pc.discoverNamedResourceInVersion(ctx, requested, version)
		if err != nil {
			discoveryErr = errors.Join(discoveryErr, err)
			if ctx.Err() != nil {
				return APIResourceMapping{}, false, discoveryErr
			}
			continue
		}
		if found {
			return mapping, true, nil
		}
		if stale && slices.Contains(orderedVersions, version) {
			staleVersions = append(staleVersions, version)
		}
	}
	if len(staleVersions) > 0 {
		discoveryErr = errors.Join(discoveryErr, fmt.Errorf(
			"advertised API version %s/%s became unavailable during discovery; retry",
			requested.Group, strings.Join(staleVersions, ", ")))
	}
	if discoveryErr != nil {
		return APIResourceMapping{}, false, discoveryErr
	}

	// Per-version documents can each be valid while describing different points
	// in a resource-version transition. Refresh the version set and inspect the
	// resource-level discovery document before accepting a negative result.
	refreshedVersions, err := pc.discoverNamedVersions(ctx, requested)
	if err != nil {
		return APIResourceMapping{}, false, err
	}
	if refreshedVersions == nil {
		return APIResourceMapping{}, false, nil
	}
	if !sameVersionSet(orderedVersions, refreshedVersions) {
		return APIResourceMapping{}, false, fmt.Errorf(
			"advertised API versions for %q changed during discovery from %v to %v; retry",
			requested.Group, orderedVersions, refreshedVersions)
	}
	return pc.findAggregatedResourceMapping(ctx, "/apis", requested, refreshedVersions)
}

// discoverNamedVersions returns nil, nil only for a recognized absent API group.
func (pc *ProxyClient) discoverNamedVersions(ctx context.Context, requested schema.GroupVersionKind) ([]string, error) {
	statusCode, body, err := pc.getDiscoveryDocument(ctx, "/apis/"+requested.Group)
	if err != nil {
		return nil, err
	}
	if statusCode == http.StatusNotFound {
		if isKubernetesNotFoundStatus(body) {
			return nil, nil
		}
		definitelyAbsent, ambiguous := classifyDiscoveryNotFound(body)
		if definitelyAbsent {
			return nil, nil
		}
		if ambiguous != "" {
			return nil, fmt.Errorf("ambiguous API group discovery 404: %s", ambiguous)
		}
	}
	if statusCode != http.StatusOK {
		return nil, fmt.Errorf("API group discovery for %q returned HTTP %d: %s", requested.Group, statusCode, body)
	}

	var apiGroup metav1.APIGroup
	if err := json.Unmarshal(body, &apiGroup); err != nil {
		return nil, fmt.Errorf("failed to decode API group discovery for %q: %w", requested.Group, err)
	}
	if apiGroup.Name != requested.Group {
		return nil, fmt.Errorf("API group discovery for %q returned group %q", requested.Group, apiGroup.Name)
	}
	return orderedNamedVersions(apiGroup, requested)
}

func orderedNamedVersions(apiGroup metav1.APIGroup, requested schema.GroupVersionKind) ([]string, error) {
	versions := make([]string, 0, len(apiGroup.Versions)+1)
	appendVersion := func(groupVersion string) error {
		if groupVersion == "" {
			return nil
		}
		parsed, err := schema.ParseGroupVersion(groupVersion)
		if err != nil {
			return fmt.Errorf("invalid discovered group version %q: %w", groupVersion, err)
		}
		if parsed.Group != requested.Group {
			return fmt.Errorf("discovered group version %q belongs to group %q, want %q", groupVersion, parsed.Group, requested.Group)
		}
		if !slices.Contains(versions, parsed.Version) {
			versions = append(versions, parsed.Version)
		}
		return nil
	}
	if err := appendVersion(apiGroup.PreferredVersion.GroupVersion); err != nil {
		return nil, err
	}
	for _, version := range apiGroup.Versions {
		if err := appendVersion(version.GroupVersion); err != nil {
			return nil, err
		}
	}
	if len(versions) == 0 {
		return nil, fmt.Errorf("API group discovery for %q advertised no versions", requested.Group)
	}

	preferredVersion := ""
	if apiGroup.PreferredVersion.GroupVersion != "" {
		preferredParsed, err := schema.ParseGroupVersion(apiGroup.PreferredVersion.GroupVersion)
		if err != nil {
			return nil, fmt.Errorf("invalid preferred group version %q: %w", apiGroup.PreferredVersion.GroupVersion, err)
		}
		preferredVersion = preferredParsed.Version
	}
	ordered := make([]string, 0, len(versions))
	if preferredVersion != "" && slices.Contains(versions, preferredVersion) {
		ordered = append(ordered, preferredVersion)
	}
	alternatives := make([]string, 0, len(versions))
	for _, version := range versions {
		if version != preferredVersion {
			alternatives = append(alternatives, version)
		}
	}
	sort.Strings(alternatives)
	return append(ordered, alternatives...), nil
}

func (pc *ProxyClient) discoverNamedResourceInVersion(ctx context.Context, requested schema.GroupVersionKind, version string) (APIResourceMapping, bool, bool, error) {
	gvk := requested
	gvk.Version = version
	if err := validatePathSegments(gvk, "", "", ""); err != nil {
		return APIResourceMapping{}, false, false, err
	}
	path := fmt.Sprintf("/apis/%s/%s", requested.Group, version)
	statusCode, body, err := pc.getDiscoveryDocument(ctx, path)
	if err != nil {
		return APIResourceMapping{}, false, false, err
	}
	if statusCode == http.StatusNotFound {
		if isKubernetesNotFoundStatus(body) {
			return APIResourceMapping{}, false, true, nil
		}
		definitelyAbsent, ambiguous := classifyDiscoveryNotFound(body)
		if definitelyAbsent {
			return APIResourceMapping{}, false, true, nil
		}
		if ambiguous != "" {
			return APIResourceMapping{}, false, false, fmt.Errorf("ambiguous API version discovery 404 for %q: %s", path, ambiguous)
		}
	}
	if statusCode != http.StatusOK {
		return APIResourceMapping{}, false, false, fmt.Errorf("API version discovery for %q returned HTTP %d: %s", path, statusCode, body)
	}

	var resources metav1.APIResourceList
	if err := json.Unmarshal(body, &resources); err != nil {
		return APIResourceMapping{}, false, false, fmt.Errorf("failed to decode API resource discovery for %q: %w", path, err)
	}
	if resources.GroupVersion != requested.Group+"/"+version {
		return APIResourceMapping{}, false, false, fmt.Errorf("API resource discovery for %q returned groupVersion %q", path, resources.GroupVersion)
	}
	for _, resource := range resources.APIResources {
		if resource.Kind != requested.Kind || strings.Contains(resource.Name, "/") {
			continue
		}
		mapping := APIResourceMapping{
			GVK:        gvk,
			GVR:        schema.GroupVersionResource{Group: requested.Group, Version: version, Resource: resource.Name},
			Namespaced: resource.Namespaced,
		}
		if err := mapping.validate(); err != nil {
			return APIResourceMapping{}, false, false, err
		}
		if err := validatePathSegments(mapping.GVK, mapping.GVR.Resource, "", ""); err != nil {
			return APIResourceMapping{}, false, false, err
		}
		return mapping, true, false, nil
	}
	return APIResourceMapping{}, false, false, nil
}

func (pc *ProxyClient) getDiscoveryDocument(ctx context.Context, path string) (int, []byte, error) {
	statusCode, _, body, err := pc.getDiscoveryDocumentWithAccept(ctx, path, "application/json")
	return statusCode, body, err
}

const discoveryRequestTimeout = 30 * time.Second

func (pc *ProxyClient) getDiscoveryDocumentWithAccept(ctx context.Context, path, accept string) (int, string, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, discoveryRequestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pc.buildProxyURL(path), nil)
	if err != nil {
		return 0, "", nil, fmt.Errorf("failed to create discovery request: %w", err)
	}
	req.Header.Set("Accept", accept)

	resp, err := pc.httpClient.Do(req)
	if err != nil {
		return 0, "", nil, fmt.Errorf("API discovery request for %q failed: %w", path, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, "", nil, fmt.Errorf("failed to read API discovery response for %q: %w", path, err)
	}
	return resp.StatusCode, resp.Header.Get("Content-Type"), body, nil
}

// findAggregatedResourceMapping uses resource-level discovery to distinguish a
// current negative result from legacy per-version documents that may be stale.
// Legacy discovery alone cannot confirm absence.
func (pc *ProxyClient) findAggregatedResourceMapping(ctx context.Context, path string, requested schema.GroupVersionKind, advertisedVersions []string) (APIResourceMapping, bool, error) {
	accept := k8sdiscovery.AcceptV2 + "," + acceptAggregatedDiscoveryV2Beta1 + "," + k8sdiscovery.AcceptV1
	statusCode, contentType, body, err := pc.getDiscoveryDocumentWithAccept(ctx, path, accept)
	if err != nil {
		return APIResourceMapping{}, false, err
	}
	if statusCode != http.StatusOK {
		return APIResourceMapping{}, false, fmt.Errorf("aggregated API discovery for %q returned HTTP %d: %s", path, statusCode, body)
	}

	group, err := validateAggregatedGroupDiscovery(path, contentType, body, requested)
	if err != nil {
		return APIResourceMapping{}, false, err
	}
	if mapping, found, err := findMappingInAggregatedGroup(path, requested, group); err != nil || found {
		return mapping, found, err
	}
	if err := confirmAggregatedResourceAbsence(requested, advertisedVersions, group); err != nil {
		return APIResourceMapping{}, false, err
	}
	return APIResourceMapping{}, false, nil
}

const acceptAggregatedDiscoveryV2Beta1 = "application/json;g=apidiscovery.k8s.io;v=v2beta1;as=APIGroupDiscoveryList"

type validatedAggregatedGroupDiscovery struct {
	versionByName      map[string]apidiscoveryv2.APIVersionDiscovery
	aggregatedVersions []string
	orderedVersions    []string
}

// validateAggregatedGroupDiscovery validates the negotiated document and the
// requested group's version inventory before inspecting resources.
func validateAggregatedGroupDiscovery(path, contentType string, body []byte,
	requested schema.GroupVersionKind) (validatedAggregatedGroupDiscovery, error) {
	var aggregatedGVK schema.GroupVersionKind
	for _, version := range []string{"v2", "v2beta1"} {
		candidate := schema.GroupVersionKind{Group: "apidiscovery.k8s.io", Version: version, Kind: "APIGroupDiscoveryList"}
		isAggregated, err := k8sdiscovery.ContentTypeIsGVK(contentType, candidate)
		if err != nil {
			return validatedAggregatedGroupDiscovery{}, fmt.Errorf("invalid aggregated API discovery Content-Type %q: %w", contentType, err)
		}
		if isAggregated {
			aggregatedGVK = candidate
			break
		}
	}
	if aggregatedGVK.Empty() {
		return validatedAggregatedGroupDiscovery{}, fmt.Errorf("aggregated API discovery for %q returned legacy or unsupported Content-Type %q; cannot confirm resource absence", path, contentType)
	}

	// v2beta1 and v2 share this JSON wire shape. Decode both into the v2 internal
	// representation, then validate the exact negotiated API version from TypeMeta.
	var document apidiscoveryv2.APIGroupDiscoveryList
	if err := json.Unmarshal(body, &document); err != nil {
		return validatedAggregatedGroupDiscovery{}, fmt.Errorf("failed to decode aggregated API discovery for %q: %w", path, err)
	}
	if document.APIVersion != aggregatedGVK.GroupVersion().String() || document.Kind != aggregatedGVK.Kind {
		return validatedAggregatedGroupDiscovery{}, fmt.Errorf("aggregated API discovery for %q returned type %q/%q", path, document.APIVersion, document.Kind)
	}

	var requestedGroup *apidiscoveryv2.APIGroupDiscovery
	for i := range document.Items {
		if document.Items[i].Name != requested.Group {
			continue
		}
		if requestedGroup != nil {
			return validatedAggregatedGroupDiscovery{}, fmt.Errorf("aggregated API discovery for %q returned duplicate group %q", path, requested.Group)
		}
		requestedGroup = &document.Items[i]
	}
	if requestedGroup == nil {
		return validatedAggregatedGroupDiscovery{}, fmt.Errorf("aggregated API discovery for %q omitted advertised API group %q", path, requested.Group)
	}
	if len(requestedGroup.Versions) == 0 {
		return validatedAggregatedGroupDiscovery{}, fmt.Errorf("aggregated API discovery for %q advertised no versions for group %q", path, requested.Group)
	}

	versionByName := make(map[string]apidiscoveryv2.APIVersionDiscovery, len(requestedGroup.Versions))
	aggregatedVersions := make([]string, 0, len(requestedGroup.Versions))
	for _, version := range requestedGroup.Versions {
		if version.Version == "" {
			return validatedAggregatedGroupDiscovery{}, fmt.Errorf("aggregated API discovery for %q returned an empty version for group %q", path, requested.Group)
		}
		if _, duplicate := versionByName[version.Version]; duplicate {
			return validatedAggregatedGroupDiscovery{}, fmt.Errorf("aggregated API discovery for %q returned duplicate version %q/%s", path, requested.Group, version.Version)
		}
		versionGVK := requested
		versionGVK.Version = version.Version
		if err := validatePathSegments(versionGVK, "", "", ""); err != nil {
			return validatedAggregatedGroupDiscovery{}, fmt.Errorf("aggregated API discovery for %q returned invalid version: %w", path, err)
		}
		versionByName[version.Version] = version
		aggregatedVersions = append(aggregatedVersions, version.Version)
	}

	orderedVersions, err := orderAggregatedVersions(*requestedGroup, requested)
	if err != nil {
		return validatedAggregatedGroupDiscovery{}, err
	}
	return validatedAggregatedGroupDiscovery{
		versionByName:      versionByName,
		aggregatedVersions: aggregatedVersions,
		orderedVersions:    orderedVersions,
	}, nil
}

func findMappingInAggregatedGroup(path string, requested schema.GroupVersionKind,
	group validatedAggregatedGroupDiscovery) (APIResourceMapping, bool, error) {
	for _, versionName := range group.orderedVersions {
		version := group.versionByName[versionName]
		seenResources := make(map[string]struct{}, len(version.Resources))
		for _, resource := range version.Resources {
			if resource.Resource == "" || strings.Contains(resource.Resource, "/") {
				return APIResourceMapping{}, false, fmt.Errorf("aggregated API discovery for %q returned invalid resource %q in %s/%s", path, resource.Resource, requested.Group, versionName)
			}
			if _, duplicate := seenResources[resource.Resource]; duplicate {
				return APIResourceMapping{}, false, fmt.Errorf("aggregated API discovery for %q returned duplicate resource %q in %s/%s", path, resource.Resource, requested.Group, versionName)
			}
			seenResources[resource.Resource] = struct{}{}
			if resource.Scope != apidiscoveryv2.ScopeCluster && resource.Scope != apidiscoveryv2.ScopeNamespace {
				return APIResourceMapping{}, false, fmt.Errorf("aggregated API discovery for %q returned invalid scope %q for %s/%s resource %q", path, resource.Scope, requested.Group, versionName, resource.Resource)
			}
			if resource.ResponseKind == nil || *resource.ResponseKind == (metav1.GroupVersionKind{}) {
				continue
			}
			responseKind := resource.ResponseKind
			if responseKind.Kind == "" || responseKind.Version == "" || responseKind.Group != requested.Group || responseKind.Version != versionName {
				return APIResourceMapping{}, false, fmt.Errorf("aggregated API discovery for %q returned inconsistent responseKind %s/%s, kind %q for %s/%s resource %q", path, responseKind.Group, responseKind.Version, responseKind.Kind, requested.Group, versionName, resource.Resource)
			}
			if responseKind.Kind != requested.Kind || version.Freshness != apidiscoveryv2.DiscoveryFreshnessCurrent {
				continue
			}
			mapping := APIResourceMapping{
				GVK:        schema.GroupVersionKind{Group: requested.Group, Version: versionName, Kind: requested.Kind},
				GVR:        schema.GroupVersionResource{Group: requested.Group, Version: versionName, Resource: resource.Resource},
				Namespaced: resource.Scope == apidiscoveryv2.ScopeNamespace,
			}
			if err := mapping.validate(); err != nil {
				return APIResourceMapping{}, false, err
			}
			if err := validatePathSegments(mapping.GVK, mapping.GVR.Resource, "", ""); err != nil {
				return APIResourceMapping{}, false, err
			}
			return mapping, true, nil
		}
	}
	return APIResourceMapping{}, false, nil
}

func confirmAggregatedResourceAbsence(requested schema.GroupVersionKind,
	advertisedVersions []string, group validatedAggregatedGroupDiscovery) error {
	if !sameVersionSet(advertisedVersions, group.aggregatedVersions) {
		return fmt.Errorf("resource-level API versions for %q changed during discovery from %v to %v; retry", requested.Group, advertisedVersions, group.aggregatedVersions)
	}
	for _, versionName := range group.aggregatedVersions {
		if group.versionByName[versionName].Freshness != apidiscoveryv2.DiscoveryFreshnessCurrent {
			return fmt.Errorf("resource-level discovery for %s/%s is %q; cannot confirm resource absence", requested.Group, versionName, group.versionByName[versionName].Freshness)
		}
	}
	return nil
}

func orderAggregatedVersions(group apidiscoveryv2.APIGroupDiscovery, requested schema.GroupVersionKind) ([]string, error) {
	apiGroup := metav1.APIGroup{Name: requested.Group}
	for _, version := range group.Versions {
		apiGroup.Versions = append(apiGroup.Versions, metav1.GroupVersionForDiscovery{
			GroupVersion: requested.Group + "/" + version.Version,
			Version:      version.Version,
		})
	}
	if len(apiGroup.Versions) > 0 {
		apiGroup.PreferredVersion = apiGroup.Versions[0]
	}
	return orderedNamedVersions(apiGroup, requested)
}

func sameVersionSet(left, right []string) bool {
	left = slices.Clone(left)
	right = slices.Clone(right)
	sort.Strings(left)
	sort.Strings(right)
	return slices.Equal(slices.Compact(left), slices.Compact(right))
}

func (pc *ProxyClient) findCoreResourceMapping(ctx context.Context, requested schema.GroupVersionKind) (APIResourceMapping, bool, error) {
	statusCode, body, err := pc.getDiscoveryDocument(ctx, "/api")
	if err != nil {
		return APIResourceMapping{}, false, err
	}
	if statusCode == http.StatusNotFound {
		if isKubernetesNotFoundStatus(body) {
			return APIResourceMapping{}, false, nil
		}
		definitelyAbsent, ambiguous := classifyDiscoveryNotFound(body)
		if definitelyAbsent {
			return APIResourceMapping{}, false, nil
		}
		if ambiguous != "" {
			return APIResourceMapping{}, false, fmt.Errorf("ambiguous core API discovery 404: %s", ambiguous)
		}
	}
	if statusCode != http.StatusOK {
		return APIResourceMapping{}, false, fmt.Errorf("core API discovery returned HTTP %d: %s", statusCode, body)
	}
	var versions metav1.APIVersions
	if err := json.Unmarshal(body, &versions); err != nil {
		return APIResourceMapping{}, false, fmt.Errorf("failed to decode core API discovery: %w", err)
	}
	if len(versions.Versions) == 0 {
		return APIResourceMapping{}, false, fmt.Errorf("core API discovery advertised no versions")
	}

	ordered := append([]string(nil), versions.Versions...)
	sort.Strings(ordered)
	if slices.Contains(ordered, requested.Version) {
		ordered = append([]string{requested.Version}, ordered...)
		ordered = slices.Compact(ordered)
	}
	for _, version := range ordered {
		path := "/api/" + version
		statusCode, body, err := pc.getDiscoveryDocument(ctx, path)
		if err != nil {
			return APIResourceMapping{}, false, err
		}
		if statusCode == http.StatusNotFound {
			if isKubernetesNotFoundStatus(body) {
				continue
			}
			definitelyAbsent, ambiguous := classifyDiscoveryNotFound(body)
			if definitelyAbsent {
				continue
			}
			if ambiguous != "" {
				return APIResourceMapping{}, false, fmt.Errorf("ambiguous core API version discovery 404 for %q: %s", path, ambiguous)
			}
		}
		if statusCode != http.StatusOK {
			return APIResourceMapping{}, false, fmt.Errorf("core API version discovery for %q returned HTTP %d: %s", path, statusCode, body)
		}
		var resources metav1.APIResourceList
		if err := json.Unmarshal(body, &resources); err != nil {
			return APIResourceMapping{}, false, fmt.Errorf("failed to decode core API resource discovery for %q: %w", path, err)
		}
		if resources.GroupVersion != "v1" && resources.GroupVersion != version {
			return APIResourceMapping{}, false, fmt.Errorf("core API resource discovery for %q returned groupVersion %q", path, resources.GroupVersion)
		}
		for _, resource := range resources.APIResources {
			if resource.Kind == requested.Kind && !strings.Contains(resource.Name, "/") {
				mapping := APIResourceMapping{
					GVK:        schema.GroupVersionKind{Group: "", Version: version, Kind: requested.Kind},
					GVR:        schema.GroupVersionResource{Group: "", Version: version, Resource: resource.Name},
					Namespaced: resource.Namespaced,
				}
				if err := mapping.validate(); err != nil {
					return APIResourceMapping{}, false, err
				}
				return mapping, true, nil
			}
		}
	}
	return APIResourceMapping{}, false, nil
}

func isKubernetesNotFoundStatus(body []byte) bool {
	var status metav1.Status
	if err := json.Unmarshal(body, &status); err != nil {
		return false
	}
	return status.Status == metav1.StatusFailure &&
		status.Reason == metav1.StatusReasonNotFound
}

func classifyDiscoveryNotFound(body []byte) (definitelyAbsent bool, ambiguous string) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return false, "empty 404 response"
	}
	if bytes.Equal(trimmed, []byte("404 page not found")) {
		return true, ""
	}
	return false, fmt.Sprintf("unexpected 404 body %q", trimmed)
}

// Create creates an object in the data plane Kubernetes API via the cluster gateway
func (pc *ProxyClient) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	gvk, err := getGVK(obj, pc.scheme)
	if err != nil {
		return err
	}

	apiPath, err := pc.buildCreatePath(gvk, obj.GetNamespace())
	if err != nil {
		return err
	}

	proxyURL := pc.buildProxyURL(apiPath)

	body, err := json.Marshal(obj)
	if err != nil {
		return fmt.Errorf("failed to marshal object: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", proxyURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := pc.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("proxy request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return pc.handleErrorResponse(resp, gvk, obj.GetName())
	}

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response: %w", err)
	}

	if err := json.Unmarshal(respBody, obj); err != nil {
		return fmt.Errorf("failed to decode response: %w", err)
	}

	return nil
}

// Update updates an object in the data plane Kubernetes API via the cluster gateway
func (pc *ProxyClient) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	gvk, err := getGVK(obj, pc.scheme)
	if err != nil {
		return err
	}

	apiPath, err := pc.buildUpdatePath(gvk, obj.GetNamespace(), obj.GetName())
	if err != nil {
		return err
	}

	proxyURL := pc.buildProxyURL(apiPath)

	body, err := json.Marshal(obj)
	if err != nil {
		return fmt.Errorf("failed to marshal object: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "PUT", proxyURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := pc.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("proxy request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return pc.handleErrorResponse(resp, gvk, obj.GetName())
	}

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response: %w", err)
	}

	if err := json.Unmarshal(respBody, obj); err != nil {
		return fmt.Errorf("failed to decode response: %w", err)
	}

	return nil
}

// Patch patches an object in the data plane Kubernetes API via the cluster gateway
func (pc *ProxyClient) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
	gvk, err := getGVK(obj, pc.scheme)
	if err != nil {
		return err
	}
	return pc.patchWithResourceMapping(ctx, obj, mappingForGVK(gvk), patch, opts...)
}

// PatchWithResourceMapping patches an object using a resource mapping obtained from API discovery.
func (pc *ProxyClient) PatchWithResourceMapping(ctx context.Context, obj client.Object,
	mapping APIResourceMapping, patch client.Patch, opts ...client.PatchOption) error {
	gvk, err := getGVK(obj, pc.scheme)
	if err != nil {
		return err
	}
	if gvk != mapping.GVK {
		return fmt.Errorf("object GVK %s does not match resource mapping GVK %s", gvk, mapping.GVK)
	}
	return pc.patchWithResourceMapping(ctx, obj, mapping, patch, opts...)
}

func (pc *ProxyClient) patchWithResourceMapping(ctx context.Context, obj client.Object,
	mapping APIResourceMapping, patch client.Patch, opts ...client.PatchOption) error {
	apiPath, err := pc.buildGetPathForMapping(mapping, obj.GetNamespace(), obj.GetName())
	if err != nil {
		return err
	}

	patchOpts := &client.PatchOptions{}
	for _, opt := range opts {
		opt.ApplyToPatch(patchOpts)
	}
	queryParams := pc.buildPatchQueryParams(patchOpts)

	proxyURL := pc.buildProxyURL(apiPath)
	if queryParams != "" {
		proxyURL += "?" + queryParams
	}

	patchData, err := patch.Data(obj)
	if err != nil {
		return fmt.Errorf("failed to get patch data: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "PATCH", proxyURL, bytes.NewReader(patchData))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", string(patch.Type()))
	req.Header.Set("Accept", "application/json")

	resp, err := pc.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("proxy request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return pc.handleErrorResponse(resp, mapping.GVK, obj.GetName())
	}

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response: %w", err)
	}

	if err := json.Unmarshal(respBody, obj); err != nil {
		return fmt.Errorf("failed to decode response: %w", err)
	}

	return nil
}

// Delete deletes an object from the data plane Kubernetes API via the cluster gateway
func (pc *ProxyClient) Delete(ctx context.Context, obj client.Object, opts ...client.DeleteOption) error {
	gvk, err := getGVK(obj, pc.scheme)
	if err != nil {
		return err
	}
	mapping := mappingForGVK(gvk)
	return pc.deleteWithResourceMapping(ctx, obj, mapping, false, opts...)
}

// DeleteWithResourceMapping deletes an object using a mapping discovered during
// the current reconciliation. It does not retain mappings between operations.
func (pc *ProxyClient) DeleteWithResourceMapping(ctx context.Context, obj client.Object, mapping APIResourceMapping, opts ...client.DeleteOption) error {
	return pc.deleteWithResourceMapping(ctx, obj, mapping, true, opts...)
}

func (pc *ProxyClient) deleteWithResourceMapping(ctx context.Context, obj client.Object, mapping APIResourceMapping, classifyNotFound bool, opts ...client.DeleteOption) error {
	apiPath, err := pc.buildGetPathForMapping(mapping, obj.GetNamespace(), obj.GetName())
	if err != nil {
		return err
	}

	proxyURL := pc.buildProxyURL(apiPath)

	// The API server reads the options from the body. Without options there is none.
	var body io.Reader
	if len(opts) > 0 {
		data, err := json.Marshal((&client.DeleteOptions{}).ApplyOptions(opts).AsDeleteOptions())
		if err != nil {
			return fmt.Errorf("failed to marshal delete options: %w", err)
		}
		body = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, "DELETE", proxyURL, body)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")

	resp, err := pc.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("proxy request failed: %w", err)
	}
	defer resp.Body.Close()

	// Any 2xx is a success, as with the controller-runtime client: the API server answers
	// 202 when the object is not deleted at once.
	if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
		return nil
	}
	if resp.StatusCode == http.StatusNotFound {
		if !classifyNotFound {
			return nil
		}
		body, readErr := io.ReadAll(resp.Body)
		if readErr != nil {
			return fmt.Errorf("failed to read delete NotFound response: %w", readErr)
		}
		var status metav1.Status
		if json.Unmarshal(body, &status) == nil &&
			status.Status == metav1.StatusFailure &&
			status.Reason == metav1.StatusReasonNotFound &&
			status.Details != nil &&
			status.Details.Name == obj.GetName() {
			detailsKind := status.Details.Kind
			if strings.EqualFold(detailsKind, mapping.GVK.Kind) ||
				strings.EqualFold(detailsKind, mapping.GVR.Resource) ||
				strings.EqualFold(detailsKind, pluralizeKind(mapping.GVK.Kind)) {
				return nil
			}
		}
		if isKubernetesNotFoundStatus(body) {
			return pc.handleErrorResponseWithBody(resp, mapping.GVK, obj.GetName(), body)
		}
		return fmt.Errorf("delete request returned ambiguous HTTP 404: %s", string(body))
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return pc.handleErrorResponse(resp, mapping.GVK, obj.GetName())
	}

	return nil
}

// DeleteAllOf deletes all objects matching the given list options
func (pc *ProxyClient) DeleteAllOf(ctx context.Context, obj client.Object, opts ...client.DeleteAllOfOption) error {
	return fmt.Errorf("DeleteAllOf not implemented for ProxyClient")
}

// Apply applies a server-side apply configuration. Not implemented for the proxy client.
func (pc *ProxyClient) Apply(ctx context.Context, obj runtime.ApplyConfiguration, opts ...client.ApplyOption) error {
	return fmt.Errorf("Apply not implemented for ProxyClient")
}

// Status returns a StatusWriter for updating object status
func (pc *ProxyClient) Status() client.StatusWriter {
	return &proxyStatusWriter{client: pc}
}

// SubResource returns a SubResourceClient for accessing subresources
func (pc *ProxyClient) SubResource(subResource string) client.SubResourceClient {
	return &proxySubResourceClient{
		client:      pc,
		subResource: subResource,
	}
}

// Scheme returns the scheme this client is using
func (pc *ProxyClient) Scheme() *runtime.Scheme {
	return pc.scheme
}

// RESTMapper returns the REST mapper
func (pc *ProxyClient) RESTMapper() meta.RESTMapper {
	// TODO: Implement proper REST mapper if needed
	return nil
}

// GroupVersionKindFor returns the GroupVersionKind for the given object
func (pc *ProxyClient) GroupVersionKindFor(obj runtime.Object) (schema.GroupVersionKind, error) {
	return getGVK(obj, pc.scheme)
}

// IsObjectNamespaced returns true if the object is namespaced
func (pc *ProxyClient) IsObjectNamespaced(obj runtime.Object) (bool, error) {
	gvk, err := pc.GroupVersionKindFor(obj)
	if err != nil {
		return false, err
	}
	return isNamespaced(gvk), nil
}

// proxyStatusWriter implements client.StatusWriter for the proxy client
type proxyStatusWriter struct {
	client *ProxyClient
}

// Create is not supported for status subresources
func (psw *proxyStatusWriter) Create(ctx context.Context, obj client.Object, subResource client.Object, opts ...client.SubResourceCreateOption) error {
	return fmt.Errorf("Create not supported for status subresource")
}

// Apply applies a server-side apply configuration to the status subresource. Not implemented for the proxy client.
func (psw *proxyStatusWriter) Apply(ctx context.Context, obj runtime.ApplyConfiguration, opts ...client.SubResourceApplyOption) error {
	return fmt.Errorf("Apply not supported for status subresource")
}

// Update updates the status subresource
func (psw *proxyStatusWriter) Update(ctx context.Context, obj client.Object, opts ...client.SubResourceUpdateOption) error {
	gvk, err := getGVK(obj, psw.client.scheme)
	if err != nil {
		return err
	}

	apiPath, err := psw.client.buildStatusPath(gvk, obj.GetNamespace(), obj.GetName())
	if err != nil {
		return err
	}

	proxyURL := psw.client.buildProxyURL(apiPath)

	body, err := json.Marshal(obj)
	if err != nil {
		return fmt.Errorf("failed to marshal object: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "PUT", proxyURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := psw.client.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("proxy request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return psw.client.handleErrorResponse(resp, gvk, obj.GetName())
	}

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response: %w", err)
	}

	if err := json.Unmarshal(respBody, obj); err != nil {
		return fmt.Errorf("failed to decode response: %w", err)
	}

	return nil
}

// Patch patches the status subresource
func (psw *proxyStatusWriter) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.SubResourcePatchOption) error {
	gvk, err := getGVK(obj, psw.client.scheme)
	if err != nil {
		return err
	}

	patchOpts := &client.SubResourcePatchOptions{}
	for _, opt := range opts {
		opt.ApplyToSubResourcePatch(patchOpts)
	}

	apiPath, err := psw.client.buildStatusPath(gvk, obj.GetNamespace(), obj.GetName())
	if err != nil {
		return err
	}

	queryParams := psw.client.buildSubResourcePatchQueryParams(patchOpts)

	proxyURL := psw.client.buildProxyURL(apiPath)
	if queryParams != "" {
		proxyURL += "?" + queryParams
	}

	patchData, err := patch.Data(obj)
	if err != nil {
		return fmt.Errorf("failed to get patch data: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "PATCH", proxyURL, bytes.NewReader(patchData))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", string(patch.Type()))
	req.Header.Set("Accept", "application/json")

	resp, err := psw.client.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("proxy request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return psw.client.handleErrorResponse(resp, gvk, obj.GetName())
	}

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response: %w", err)
	}

	if err := json.Unmarshal(respBody, obj); err != nil {
		return fmt.Errorf("failed to decode response: %w", err)
	}

	return nil
}

// proxySubResourceClient implements client.SubResourceClient
type proxySubResourceClient struct {
	client      *ProxyClient
	subResource string
}

// Get retrieves a subresource
func (psr *proxySubResourceClient) Get(ctx context.Context, obj client.Object, subResource client.Object, opts ...client.SubResourceGetOption) error {
	return fmt.Errorf("SubResource.Get not implemented for ProxyClient")
}

// Create creates a subresource
func (psr *proxySubResourceClient) Create(ctx context.Context, obj client.Object, subResource client.Object, opts ...client.SubResourceCreateOption) error {
	return fmt.Errorf("SubResource.Create not implemented for ProxyClient")
}

// Update updates a subresource
func (psr *proxySubResourceClient) Update(ctx context.Context, obj client.Object, opts ...client.SubResourceUpdateOption) error {
	return fmt.Errorf("SubResource.Update not implemented for ProxyClient")
}

// Patch patches a subresource
func (psr *proxySubResourceClient) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.SubResourcePatchOption) error {
	return fmt.Errorf("SubResource.Patch not implemented for ProxyClient")
}

// Apply applies a server-side apply configuration to a subresource. Not implemented for the proxy client.
func (psr *proxySubResourceClient) Apply(ctx context.Context, obj runtime.ApplyConfiguration, opts ...client.SubResourceApplyOption) error {
	return fmt.Errorf("SubResource.Apply not implemented for ProxyClient")
}

// buildGetPath builds the Kubernetes API path for a GET request
func (pc *ProxyClient) buildGetPath(gvk schema.GroupVersionKind, namespace, name string) (string, error) {
	return pc.buildGetPathForMapping(mappingForGVK(gvk), namespace, name)
}

func (pc *ProxyClient) buildGetPathForMapping(mapping APIResourceMapping, namespace, name string) (string, error) {
	if err := mapping.validate(); err != nil {
		return "", err
	}
	gvk := mapping.GVK
	resource := mapping.GVR.Resource
	if err := validatePathSegments(gvk, resource, namespace, name); err != nil {
		return "", err
	}

	// Core API group (empty string)
	if gvk.Group == "" {
		if namespace != "" && mapping.Namespaced {
			return fmt.Sprintf("/api/%s/namespaces/%s/%s/%s", gvk.Version, namespace, resource, name), nil
		}
		return fmt.Sprintf("/api/%s/%s/%s", gvk.Version, resource, name), nil
	}

	// Non-core API groups (e.g., apps, batch, networking.k8s.io)
	if namespace != "" && mapping.Namespaced {
		return fmt.Sprintf("/apis/%s/%s/namespaces/%s/%s/%s", gvk.Group, gvk.Version, namespace, resource, name), nil
	}
	return fmt.Sprintf("/apis/%s/%s/%s/%s", gvk.Group, gvk.Version, resource, name), nil
}

// buildListPath builds the Kubernetes API path for a LIST request
func (pc *ProxyClient) buildListPath(gvk schema.GroupVersionKind, namespace string) (string, error) {
	return pc.buildListPathForMapping(mappingForGVK(gvk), namespace)
}

func (pc *ProxyClient) buildListPathForMapping(mapping APIResourceMapping, namespace string) (string, error) {
	if err := mapping.validate(); err != nil {
		return "", err
	}
	gvk := mapping.GVK
	resource := mapping.GVR.Resource
	if err := validatePathSegments(gvk, resource, namespace, ""); err != nil {
		return "", err
	}

	// Core API group (empty string)
	if gvk.Group == "" {
		if namespace != "" && mapping.Namespaced {
			return fmt.Sprintf("/api/%s/namespaces/%s/%s", gvk.Version, namespace, resource), nil
		}
		return fmt.Sprintf("/api/%s/%s", gvk.Version, resource), nil
	}

	// Non-core API groups (e.g., apps, batch, networking.k8s.io)
	if namespace != "" && mapping.Namespaced {
		return fmt.Sprintf("/apis/%s/%s/namespaces/%s/%s", gvk.Group, gvk.Version, namespace, resource), nil
	}
	return fmt.Sprintf("/apis/%s/%s/%s", gvk.Group, gvk.Version, resource), nil
}

func mappingForGVK(gvk schema.GroupVersionKind) APIResourceMapping {
	return APIResourceMapping{
		GVK:        gvk,
		GVR:        schema.GroupVersionResource{Group: gvk.Group, Version: gvk.Version, Resource: pluralizeKind(gvk.Kind)},
		Namespaced: isNamespaced(gvk),
	}
}

func (mapping APIResourceMapping) validate() error {
	if mapping.GVK.Kind == "" || mapping.GVR.Resource == "" ||
		mapping.GVK.Group != mapping.GVR.Group || mapping.GVK.Version != mapping.GVR.Version {
		return fmt.Errorf("invalid API resource mapping: GVK %s does not match GVR %s",
			mapping.GVK, mapping.GVR)
	}
	return nil
}

// validatePathSegments checks that each part of a request path is a single
// path segment, as client-go does. Otherwise a name such as "../../other" would
// address another object once the path is cleaned on its way to the API server.
//
// It also rejects '?' and '#', which client-go escapes instead. Escaping does
// not survive here: the gateway forwards the decoded path, and the agent joins
// it into a URL string, so "orders#x" would read "orders".
func validatePathSegments(gvk schema.GroupVersionKind, resource, namespace, name string) error {
	for _, part := range []struct{ field, value string }{
		{"group", gvk.Group},
		{"version", gvk.Version},
		{"resource", resource},
		{"namespace", namespace},
		{"name", name},
	} {
		if part.value == "" {
			continue
		}
		if msgs := content.IsPathSegmentName(part.value); len(msgs) > 0 {
			return fmt.Errorf("invalid %s %q: %s", part.field, part.value, strings.Join(msgs, ", "))
		}
		if strings.ContainsAny(part.value, "?#") {
			return fmt.Errorf("invalid %s %q: may not contain '?' or '#'", part.field, part.value)
		}
	}
	return nil
}

// buildCreatePath builds the Kubernetes API path for a CREATE request
func (pc *ProxyClient) buildCreatePath(gvk schema.GroupVersionKind, namespace string) (string, error) {
	return pc.buildListPath(gvk, namespace)
}

// buildUpdatePath builds the Kubernetes API path for an UPDATE request
func (pc *ProxyClient) buildUpdatePath(gvk schema.GroupVersionKind, namespace, name string) (string, error) {
	return pc.buildGetPath(gvk, namespace, name)
}

// buildDeletePath builds the Kubernetes API path for a DELETE request
func (pc *ProxyClient) buildDeletePath(gvk schema.GroupVersionKind, namespace, name string) (string, error) {
	return pc.buildGetPath(gvk, namespace, name)
}

// buildStatusPath builds the Kubernetes API path for status subresource
func (pc *ProxyClient) buildStatusPath(gvk schema.GroupVersionKind, namespace, name string) (string, error) {
	apiPath, err := pc.buildGetPath(gvk, namespace, name)
	if err != nil {
		return "", err
	}
	return apiPath + "/status", nil
}

// buildListQueryParams builds query parameters for list requests
func (pc *ProxyClient) buildListQueryParams(opts *client.ListOptions) string {
	params := []string{}

	if opts.LabelSelector != nil {
		params = append(params, "labelSelector="+opts.LabelSelector.String())
	}

	if opts.FieldSelector != nil {
		params = append(params, "fieldSelector="+opts.FieldSelector.String())
	}

	if opts.Limit > 0 {
		params = append(params, fmt.Sprintf("limit=%d", opts.Limit))
	}

	if opts.Continue != "" {
		params = append(params, "continue="+opts.Continue)
	}

	return strings.Join(params, "&")
}

// buildPatchQueryParams builds query parameters for patch requests
func (pc *ProxyClient) buildPatchQueryParams(opts *client.PatchOptions) string {
	params := []string{}

	// fieldManager is required for Server-Side Apply
	if opts.FieldManager != "" {
		params = append(params, "fieldManager="+url.QueryEscape(opts.FieldManager))
	}

	// force is used to force ownership transfer for Server-Side Apply
	if opts.Force != nil && *opts.Force {
		params = append(params, "force=true")
	}

	// dryRun makes the server run the whole request without storing the result
	for _, dryRun := range opts.DryRun {
		params = append(params, "dryRun="+url.QueryEscape(dryRun))
	}

	return strings.Join(params, "&")
}

// buildSubResourcePatchQueryParams builds query parameters for subresource patch requests
func (pc *ProxyClient) buildSubResourcePatchQueryParams(opts *client.SubResourcePatchOptions) string {
	params := []string{}

	// fieldManager is required for Server-Side Apply
	if opts.FieldManager != "" {
		params = append(params, "fieldManager="+url.QueryEscape(opts.FieldManager))
	}

	// force is used to force ownership transfer for Server-Side Apply
	if opts.Force != nil && *opts.Force {
		params = append(params, "force=true")
	}

	// dryRun makes the server run the whole request without storing the result
	for _, dryRun := range opts.DryRun {
		params = append(params, "dryRun="+url.QueryEscape(dryRun))
	}

	return strings.Join(params, "&")
}

// handleErrorResponse converts HTTP error responses to Kubernetes API errors
func (pc *ProxyClient) handleErrorResponse(resp *http.Response, gvk schema.GroupVersionKind, name string) error {
	body, _ := io.ReadAll(resp.Body)
	return pc.handleErrorResponseWithBody(resp, gvk, name, body)
}

func (pc *ProxyClient) handleErrorResponseWithBody(resp *http.Response, gvk schema.GroupVersionKind, name string, body []byte) error {
	// Try to parse as Kubernetes Status object
	var status metav1.Status
	if err := json.Unmarshal(body, &status); err == nil && status.Status == "Failure" {
		return &apierrors.StatusError{ErrStatus: status}
	}

	// Create appropriate error based on status code
	gr := schema.GroupResource{Group: gvk.Group, Resource: pluralizeKind(gvk.Kind)}
	errMsg := string(body)

	switch resp.StatusCode {
	case http.StatusNotFound:
		return apierrors.NewNotFound(gr, name)
	case http.StatusConflict:
		return apierrors.NewConflict(gr, name, fmt.Errorf("%s", errMsg))
	case http.StatusForbidden:
		return apierrors.NewForbidden(gr, name, fmt.Errorf("%s", errMsg))
	case http.StatusUnauthorized:
		return apierrors.NewUnauthorized(errMsg)
	case http.StatusBadRequest:
		return apierrors.NewBadRequest(errMsg)
	case http.StatusInternalServerError, http.StatusServiceUnavailable:
		return apierrors.NewInternalError(fmt.Errorf("%s", errMsg))
	default:
		return fmt.Errorf("proxy request failed with status %d: %s", resp.StatusCode, errMsg)
	}
}

// getGVKForList extracts GVK from a list object
func getGVKForList(list client.ObjectList, scheme *runtime.Scheme) (schema.GroupVersionKind, error) {
	gvk, err := getGVK(list, scheme)
	if err != nil {
		return schema.GroupVersionKind{}, err
	}

	// Convert list GVK to item GVK (e.g., PodList -> Pod)
	kind := strings.TrimSuffix(gvk.Kind, "List")
	return schema.GroupVersionKind{
		Group:   gvk.Group,
		Version: gvk.Version,
		Kind:    kind,
	}, nil
}

// pluralizeKind converts a Kind to its plural resource form
func pluralizeKind(kind string) string {
	// Simple pluralization - add 's' or 'es'
	// This works for most Kubernetes resources
	lower := strings.ToLower(kind)

	// Special cases
	switch lower {
	case "endpoints":
		return "endpoints"
	case "ingress":
		return "ingresses"
	case "networkpolicy":
		return "networkpolicies"
	}

	// General rules
	if strings.HasSuffix(lower, "s") || strings.HasSuffix(lower, "x") ||
		strings.HasSuffix(lower, "ch") || strings.HasSuffix(lower, "sh") {
		return lower + "es"
	}
	if strings.HasSuffix(lower, "y") && len(lower) > 1 {
		// Check if the letter before 'y' is a consonant
		beforeY := lower[len(lower)-2]
		if beforeY != 'a' && beforeY != 'e' && beforeY != 'i' && beforeY != 'o' && beforeY != 'u' {
			return lower[:len(lower)-1] + "ies"
		}
	}
	return lower + "s"
}

// isNamespaced returns true if the resource is namespaced
func isNamespaced(gvk schema.GroupVersionKind) bool {
	clusterScoped := map[string]bool{
		"Namespace":                      true,
		"Node":                           true,
		"PersistentVolume":               true,
		"ClusterRole":                    true,
		"ClusterRoleBinding":             true,
		"StorageClass":                   true,
		"CustomResourceDefinition":       true,
		"APIService":                     true,
		"ValidatingWebhookConfiguration": true,
		"MutatingWebhookConfiguration":   true,
		"PriorityClass":                  true,
	}

	return !clusterScoped[gvk.Kind]
}

// getGVK extracts GroupVersionKind from a runtime.Object using the scheme
func getGVK(obj runtime.Object, scheme *runtime.Scheme) (schema.GroupVersionKind, error) {
	gvks, _, err := scheme.ObjectKinds(obj)
	if err != nil {
		return schema.GroupVersionKind{}, fmt.Errorf("failed to get GVK: %w", err)
	}
	if len(gvks) == 0 {
		return schema.GroupVersionKind{}, fmt.Errorf("no GVK found for object")
	}
	return gvks[0], nil
}

// ProxyTLSConfig is defined in client.go to avoid import cycles
// We reference it here for type safety

// buildProxyTLSConfig builds a TLS config for the HTTP proxy client.
// TLS verification is enabled by default against the system root CA pool.
// To pin a CA, set CACertPath. To skip verification (development only), set
// Insecure=true explicitly — silent fallback to InsecureSkipVerify is not
// supported.
func buildProxyTLSConfig(tlsConfig *ProxyTLSConfig) (*tls.Config, error) {
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
	}

	// No config → use default verification with the system root pool.
	if tlsConfig == nil {
		return cfg, nil
	}

	if tlsConfig.Insecure {
		// #nosec G402 -- Insecure mode is gated on explicit caller opt-in for development.
		cfg.InsecureSkipVerify = true
	} else if tlsConfig.CACertPath != "" {
		// Load CA certificate for server verification.
		caCert, err := os.ReadFile(tlsConfig.CACertPath)
		if err != nil {
			return nil, fmt.Errorf("failed to read CA certificate: %w", err)
		}

		caCertPool := x509.NewCertPool()
		if !caCertPool.AppendCertsFromPEM(caCert) {
			return nil, fmt.Errorf("failed to parse CA certificate")
		}
		cfg.RootCAs = caCertPool
	}

	// Load client certificate and key for mTLS authentication
	if tlsConfig.ClientCertPath != "" || tlsConfig.ClientKeyPath != "" {
		if tlsConfig.ClientCertPath == "" || tlsConfig.ClientKeyPath == "" {
			return nil, fmt.Errorf("both ClientCertPath and ClientKeyPath must be set for mTLS")
		}
		clientCert, err := tls.LoadX509KeyPair(tlsConfig.ClientCertPath, tlsConfig.ClientKeyPath)
		if err != nil {
			return nil, fmt.Errorf("failed to load client certificate and key: %w", err)
		}
		cfg.Certificates = []tls.Certificate{clientCert}
	}

	return cfg, nil
}
