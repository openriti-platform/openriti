// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

// Command crd-schema-generator packages the release CRD YAML for the linter and language server.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/openriti-platform/openriti/tools/language-server/crdschema"
	"github.com/openriti-platform/openriti/tools/language-server/lint/templatever"
)

// explicitVersionRE accepts the version strings allowed in the config file.
var explicitVersionRE = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
var releaseVersionRE = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)` +
	`(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?` +
	`(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)

// defaultRoot is the fallback OpenChoreo checkout when no sources are listed.
const defaultRoot = "."

// versionFileName is the manifest the generator updates and the rule engine reads.
const versionFileName = "template-version.json"

// job is one generation target resolved from the config file.
type job struct {
	root    string
	version string
}

func main() {
	defaultConfig := defaultConfigPath()
	cfgFile := flag.String("config", defaultConfig,
		"Path to the generator configuration; relative paths inside it use the working directory")
	versionOverride := flag.String("template-version", "", "Explicit vX.Y.Z template version")
	noManifest := flag.Bool("no-manifest", false, "Leave the shared manifest to the release coordinator")
	flag.Bool("strict", false, "Require a complete CRD set (always enabled)")
	listFiles := flag.Bool("list-files", false, "Print expected schema filenames as JSON")
	flag.Parse()
	if flag.NArg() > 0 {
		fmt.Fprintf(os.Stderr,
			"crd-schema-generator takes no arguments; edit the config file to change paths. Unknown: %v\n", flag.Args())
		os.Exit(2)
	}

	if *versionOverride != "" && !explicitVersionRE.MatchString(*versionOverride) {
		fmt.Fprintln(os.Stderr, "invalid --template-version: want vX.Y.Z")
		os.Exit(2)
	}
	configPath := *cfgFile
	if *listFiles && configPath == defaultConfig {
		if _, err := os.Stat(configPath); errors.Is(err, os.ErrNotExist) {
			configPath = ""
		}
	}
	jobs, templatesDir, err := resolveJobs(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to prepare jobs: %v\n", err)
		os.Exit(1)
	}

	assets := make(map[string]map[string][]byte, len(jobs))
	for _, j := range jobs {
		if *versionOverride != "" {
			j.version = *versionOverride
		}
		if err := resolveJobVersion(&j); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if _, exists := assets[j.version]; exists {
			fmt.Fprintf(os.Stderr, "duplicate source for %s\n", j.version)
			os.Exit(1)
		}
		files, err := crdschema.Sources(os.DirFS(j.root))
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", j.root, err)
			os.Exit(1)
		}
		assets[j.version] = files
	}
	if *listFiles {
		if len(assets) != 1 {
			fmt.Fprintln(os.Stderr, "--list-files requires one release source")
			os.Exit(2)
		}
		for _, files := range assets {
			if err := json.NewEncoder(os.Stdout).Encode(crdschema.Names(files)); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
		return
	}
	var generated []string
	for version, files := range assets {
		targetDir := filepath.Join(templatesDir, versionDir(version))
		if err := publishCRDs(targetDir, files); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("Wrote %d CRDs to %s\n", len(files), targetDir)
		generated = append(generated, version)
	}

	if *noManifest {
		return
	}
	latest, err := updateVersionFile(templatesDir, generated)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not update %s: %v\n", filepath.Join(templatesDir, versionFileName), err)
		os.Exit(1)
	}
	fmt.Printf("updated %s (latest %s)\n", filepath.Join(templatesDir, versionFileName), latest)
}

// resolveJobs builds the generation jobs and the template directory from the
// config file; a config with no sources falls back to the default root.
func resolveJobs(configPath string) ([]job, string, error) {
	if configPath == "" {
		return []job{{root: defaultRoot}}, defaultTemplatesDir, nil
	}
	cfg, err := loadConfig(configPath)
	if err != nil {
		return nil, "", err
	}
	templates := cfg.TemplatesDirOrDefault()

	if len(cfg.Sources) == 0 {
		return []job{{root: defaultRoot}}, templates, nil
	}
	jobs := make([]job, 0, len(cfg.Sources))
	for _, source := range cfg.Sources {
		if source.Version != "" && !explicitVersionRE.MatchString(source.Version) {
			return nil, "", fmt.Errorf("invalid version %q (want vX.Y.Z)", source.Version)
		}
		jobs = append(jobs, job{root: source.Root, version: source.Version})
	}
	return jobs, templates, nil
}

// resolveJobVersion verifies that a requested version belongs to the selected checkout.
func resolveJobVersion(j *job) error {
	raw, err := os.ReadFile(filepath.Join(j.root, "VERSION"))
	if err != nil {
		return fmt.Errorf("resolve release version for %s: %w", j.root, err)
	}
	version := strings.TrimSpace(string(raw))
	match := releaseVersionRE.FindStringSubmatch(version)
	if match == nil {
		return fmt.Errorf("%s: invalid VERSION %q", j.root, version)
	}
	actual := "v" + strings.Join(match[1:4], ".")
	if j.version != "" && j.version != actual {
		return fmt.Errorf("%s: requested template version %s does not match VERSION %s", j.root, j.version, actual)
	}
	j.version = actual
	return nil
}

// versionDir returns the folder name for a version, e.g. "template-v1.3.0".
func versionDir(version string) string {
	return "template-" + version
}

// updateVersionFile writes the manifest listing every template-v* folder plus
// the versions generated in this run, sorted ascending, with latest pointing at
// the greatest version. Regenerating an older tag never demotes latest.
func updateVersionFile(templatesDir string, generated []string) (string, error) {
	manifestPath := filepath.Join(templatesDir, versionFileName)

	versions := make(map[string]bool, len(generated))
	for _, v := range generated {
		if explicitVersionRE.MatchString(v) {
			versions[v] = true
		}
	}
	entries, err := os.ReadDir(templatesDir)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "template-v") {
			continue
		}
		versions[strings.TrimPrefix(e.Name(), "template-")] = true
	}

	if len(versions) == 0 {
		return "", fmt.Errorf("no template versions found in %s", templatesDir)
	}

	names := make([]string, 0, len(versions))
	for v := range versions {
		names = append(names, v)
	}
	sort.Slice(names, func(i, j int) bool {
		return templatever.Compare(names[i], names[j]) < 0
	})
	latest := names[len(names)-1]

	data, err := templatever.Marshal(templatever.File{Latest: latest, Versions: names})
	if err != nil {
		return "", err
	}
	return latest, os.WriteFile(manifestPath, data, 0o600)
}

// publishCRDs replaces only the requested release after writing all CRDs.
func publishCRDs(target string, files map[string][]byte) error {
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".crd-stage-")
	if err != nil {
		return err
	}
	defer func() {
		if stage != "" {
			_ = os.RemoveAll(stage)
		}
	}()
	next := filepath.Join(stage, "next")
	if err := os.Mkdir(next, 0o755); err != nil {
		return err
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(next, name), data, 0o600); err != nil {
			return err
		}
	}
	previous := filepath.Join(stage, "previous")
	if err := os.Rename(target, previous); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(next, target); err != nil {
		if restore := os.Rename(previous, target); restore != nil && !os.IsNotExist(restore) {
			// Retain the backup if restoration fails.
			backup := stage
			stage = ""
			return fmt.Errorf("%w; previous templates retained at %s: %w", err, backup, restore)
		}
		return err
	}
	return nil
}
