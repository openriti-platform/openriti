// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package template

import (
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	kschema "k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/openriti-platform/openriti/tools/language-server/crdschema"
	"github.com/openriti-platform/openriti/tools/language-server/lint/parser"
	"github.com/openriti-platform/openriti/tools/language-server/lint/ruleengine/schema"
	"github.com/openriti-platform/openriti/tools/language-server/lint/templatever"
	"github.com/openriti-platform/openriti/tools/language-server/templates"
)

const versionFileName = "template-version.json"

// LatestVersion is the default template version used when the user has not
// selected another one explicitly. It is populated from template-version.json
// at startup.
var LatestVersion string

// versionsOnce guards the one-time population of LatestVersion and
// availableVersions from template-version.json.
var (
	versionsOnce sync.Once
	versionsErr  error
)

// loadVersions reads the version manifest packaged with this executable.
func loadVersions() {
	versionsOnce.Do(func() {
		data, err := templates.FS.ReadFile(versionFileName)
		if err != nil {
			versionsErr = err
			return
		}
		file, err := templatever.Parse(data)
		if err != nil {
			versionsErr = err
			return
		}
		populateVersions(file)
	})
}

// populateVersions installs the parsed manifest into the package-level state.
func populateVersions(f templatever.File) {
	versions := make([]string, 0, len(f.Versions))
	set := make(map[string]bool, len(f.Versions))
	for _, v := range f.Versions {
		if v == "" || set[v] {
			continue
		}
		set[v] = true
		versions = append(versions, v)
	}
	availableVersions = versions
	LatestVersion = f.Latest
	if LatestVersion == "" || !contains(availableVersions, LatestVersion) {
		LatestVersion = latestOf(versions)
	}
}

// latestOf returns the greatest version of the given list.
func latestOf(versions []string) string {
	if len(versions) == 0 {
		return ""
	}
	best := versions[0]
	for _, v := range versions[1:] {
		if templatever.Compare(v, best) > 0 {
			best = v
		}
	}
	return best
}

// contains reports whether v is present in versions.
func contains(versions []string, v string) bool {
	for _, x := range versions {
		if x == v {
			return true
		}
	}
	return false
}

// AvailableVersions returns the names of every template version shipped with
// occ, sorted ascending.
func AvailableVersions() []string {
	loadVersions()
	out := make([]string, len(availableVersions))
	copy(out, availableVersions)
	return out
}

// kindSpec retains diagnostic names used by existing CLI and editor integrations.
type kindSpec struct {
	kind     string
	prefix   string
	ruleName string
}

var kinds = []kindSpec{
	{kind: "Project", prefix: "project", ruleName: "project-rules"},
	{kind: "Component", prefix: "component", ruleName: "component"},
	{kind: "ComponentType", prefix: "component-type", ruleName: "componenttype-rules"},
	{kind: "ClusterComponentType", prefix: "cluster-component-type", ruleName: "clustercomponenttype-rules"},
	{kind: "Environment", prefix: "environment", ruleName: "environment-rules"},
	{kind: "DeploymentPipeline", prefix: "deploymentpipeline", ruleName: "deploymentpipeline-rules"},
	{kind: "ProjectReleaseBinding", prefix: "project-release-binding", ruleName: "projectreleasebinding-rules"},
	{kind: "ReleaseBinding", prefix: "release-binding", ruleName: "releasebinding-rules"},
	{kind: "Workflow", prefix: "workflow", ruleName: "workflow-rules"},
	{kind: "ClusterWorkflow", prefix: "cluster-workflow", ruleName: "clusterworkflow-rules"},
	{kind: "WorkflowRun", prefix: "workflow-run", ruleName: "workflowrun-rules"},
	{kind: "Workload", prefix: "workload", ruleName: "workload-rules"},
	{kind: "ClusterProjectType", prefix: "cluster-project-type", ruleName: "clusterprojecttype-rules"},
	{kind: "ClusterResourceType", prefix: "cluster-resource-type", ruleName: "clusterresourcetype-rules"},
	{kind: "ResourceType", prefix: "resource-type", ruleName: "resourcetype-rules"},
	{kind: "ClusterDataPlane", prefix: "cluster-data-plane", ruleName: "clusterdataplane-rules"},
	{kind: "ClusterObservabilityPlane", prefix: "cluster-observability-planes", ruleName: "cluster-observability-planes-rules"},
	{kind: "Trait", prefix: "trait", ruleName: "trait-rules"},
	{kind: "ClusterTrait", prefix: "cluster-trait", ruleName: "cluster-trait"},
	// Namespaced config kinds.
	{kind: "AuthzRole", prefix: "authz-role", ruleName: "authz-role-rules"},
	{kind: "AuthzRoleBinding", prefix: "authz-role-binding", ruleName: "authz-role-binding-rules"},
	{kind: "DataPlane", prefix: "data-plane", ruleName: "data-plane-rules"},
	{kind: "ObservabilityAlertRule", prefix: "observability-alert-rule", ruleName: "observability-alert-rule-rules"},
	{kind: "ObservabilityAlertsNotificationChannel", prefix: "observability-alerts-notification-channel", ruleName: "observability-alerts-notification-channel-rules"},
	{kind: "ObservabilityPlane", prefix: "observability-plane", ruleName: "observability-plane-rules"},
	{kind: "ProjectType", prefix: "project-type", ruleName: "project-type-rules"},
	{kind: "Resource", prefix: "resource", ruleName: "resource-rules"},
	{kind: "ResourceReleaseBinding", prefix: "resource-release-binding", ruleName: "resource-release-binding-rules"},
	{kind: "SecretReference", prefix: "secret-reference", ruleName: "secret-reference-rules"},
	{kind: "WorkflowPlane", prefix: "workflow-plane", ruleName: "workflow-plane-rules"},
	// Namespaced controller-managed release artifacts.
	{kind: "ComponentRelease", prefix: "component-release", ruleName: "component-release-rules"},
	{kind: "ProjectRelease", prefix: "project-release", ruleName: "project-release-rules"},
	{kind: "RenderedRelease", prefix: "rendered-release", ruleName: "rendered-release-rules"},
	{kind: "ResourceRelease", prefix: "resource-release", ruleName: "resource-release-rules"},
	// Cluster-scoped kinds.
	{kind: "ClusterAuthzRole", prefix: "cluster-authz-role", ruleName: "cluster-authz-role-rules"},
	{kind: "ClusterAuthzRoleBinding", prefix: "cluster-authz-role-binding", ruleName: "cluster-authz-role-binding-rules"},
	{kind: "ClusterWorkflowPlane", prefix: "cluster-workflow-plane", ruleName: "cluster-workflow-plane-rules"},
}

var (
	kindIndex         = make(map[string]kindSpec, len(kinds))
	loadOnce          sync.Once
	loadErr           error
	currentVersionVal atomic.Value
	availableVersions []string
)

// init stores the default template version. It must run after loadVersions so
// SchemaFor/RulesForKind work even before SetVersion is called.
func init() {
	loadVersions()
	currentVersionVal.Store(LatestVersion)
}

// currentVersion returns the active template version as a string.
func currentVersion() string {
	return currentVersionVal.Load().(string)
}

// releaseSchemas is immutable after construction and shared by CLI and LSP.
type releaseSchemas struct {
	byGVK    map[kschema.GroupVersionKind]*schema.CRD
	defaults map[string]*schema.CRD
	versions map[string]bool
}

func readRelease(source fs.FS, directory string) (releaseSchemas, error) {
	set := crdschema.NewSet()
	entries, err := fs.ReadDir(source, directory)
	if err != nil {
		return releaseSchemas{}, err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}
		file := directory + "/" + entry.Name()
		raw, err := fs.ReadFile(source, file)
		if err != nil {
			return releaseSchemas{}, err
		}
		if err := set.Add(file, raw); err != nil {
			return releaseSchemas{}, err
		}
	}
	catalog := releaseSchemas{
		byGVK: make(map[kschema.GroupVersionKind]*schema.CRD), defaults: make(map[string]*schema.CRD), versions: make(map[string]bool),
	}
	for gvk, def := range set.Definitions {
		apiVersion := gvk.GroupVersion().String()
		resource, err := schema.NewCRD(def, apiVersion, gvk.Kind)
		if err != nil {
			return releaseSchemas{}, fmt.Errorf("%s: %w", gvk, err)
		}
		catalog.byGVK[gvk] = resource
		catalog.versions[apiVersion] = true
		if def.Storage && (catalog.defaults[gvk.Kind] == nil || strings.HasPrefix(apiVersion, parser.OpenRitiAPIPrefix)) {
			catalog.defaults[gvk.Kind] = resource
		}
	}
	if len(catalog.byGVK) == 0 {
		return releaseSchemas{}, fmt.Errorf("%s contains no served CRD schemas", directory)
	}
	return catalog, nil
}

func load() error {
	loadOnce.Do(func() {
		for _, ks := range kinds {
			kindIndex[ks.kind] = ks
		}
		schemasByVersion = make(map[string]releaseSchemas, len(availableVersions))
		for _, version := range availableVersions {
			catalog, err := readRelease(templates.FS, "template-"+version)
			if err != nil {
				loadErr = fmt.Errorf("load schema template %s: %w", version, err)
				return
			}
			schemasByVersion[version] = catalog
			for kind := range catalog.defaults {
				embeddedKinds[kind] = true
			}
		}
	})
	return loadErr
}

var schemasByVersion map[string]releaseSchemas
var embeddedKinds = make(map[string]bool)

// RecognizesKind reports whether any packaged release declares the kind.
// Schema lookup and completion still use the selected release.
func RecognizesKind(kind string) bool {
	_ = load()
	return embeddedKinds[kind]
}

func activeCatalog() releaseSchemas {
	_ = load()
	return schemasByVersion[currentVersion()]
}

func resourceSchema(apiVersion, kind string) *schema.CRD {
	catalog := activeCatalog()
	if apiVersion == "" {
		return catalog.defaults[kind]
	}
	gv, err := kschema.ParseGroupVersion(apiVersion)
	if err != nil {
		return nil
	}
	if resource := catalog.byGVK[gv.WithKind(kind)]; resource != nil {
		return resource
	}
	alternate, err := kschema.ParseGroupVersion(parser.AlternateAPIVersion(apiVersion))
	if err == nil && alternate.Group != "" {
		return catalog.byGVK[alternate.WithKind(kind)]
	}
	return nil
}

func SupportsAPIVersion(apiVersion string) bool {
	versions := activeCatalog().versions
	return versions[apiVersion] || versions[parser.AlternateAPIVersion(apiVersion)]
}

func knownKinds() []string {
	catalog := activeCatalog()
	kinds := make([]string, 0, len(catalog.defaults))
	for kind := range catalog.defaults {
		kinds = append(kinds, kind)
	}
	slices.Sort(kinds)
	return kinds
}

// SetVersion selects the template version used by SchemaFor, RulesForKind,
// and AllKinds. It accepts a concrete version such as "v1.2.0" or the alias
// "latest" (which maps to LatestVersion). An unknown version is rejected with
// an error listing the available versions.
func SetVersion(version string) error {
	if version == "" || version == "latest" {
		version = LatestVersion
	}
	for _, v := range availableVersions {
		if version == v {
			// Eagerly load so a bad/broken version surfaces before it is used.
			if err := load(); err != nil {
				return fmt.Errorf("load template %s: %w", version, err)
			}
			currentVersionVal.Store(version)
			return nil
		}
	}
	return fmt.Errorf("unknown template version %q (available: %s); select an available version or install a riti release containing the required templates", version, strings.Join(availableVersions, ", "))
}

// CurrentVersion returns the active template version. When no explicit
// selection has been made it returns LatestVersion.
func CurrentVersion() string {
	return currentVersion()
}

// LoadError returns the error that occurred while loading the template
// version manifest or the schema registry, or nil when both loaded
// successfully or have not been loaded yet.
func LoadError() error {
	loadVersions()
	if versionsErr != nil {
		return versionsErr
	}
	return load()
}

// SchemaFor returns the storage version's fields for kind-only editor requests.
func SchemaFor(kind string) *schema.FieldSchema {
	return SchemaForResource("", kind)
}

// SchemaForResource resolves the schema using the document's declared API version.
func SchemaForResource(apiVersion, kind string) *schema.FieldSchema {
	if found := resourceSchema(apiVersion, kind); found != nil {
		return found.Fields
	}
	return nil
}
