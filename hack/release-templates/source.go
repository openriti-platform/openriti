// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/openriti-platform/openriti/tools/language-server/lint/templatever"
)

func (c *coordinator) publishSourceTemplates(assets, version string) error {
	source := filepath.Join(c.root, "tools", "language-server", "templates")
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("source template catalog is not a directory: %s", source)
	}
	celDir := filepath.Join(source, "cel-envs")
	if info, err := os.Lstat(celDir); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("CEL template catalog is not a directory: %s", celDir)
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	data, err := os.ReadFile(filepath.Join(source, manifestFile))
	if err != nil {
		return err
	}
	catalog, err := templatever.Parse(data)
	if err != nil {
		return err
	}
	if !slices.Contains(catalog.Versions, version) {
		catalog.Versions = append(catalog.Versions, version)
	}
	catalog.Latest = version
	data, err = templatever.Marshal(catalog)
	if err != nil {
		return err
	}

	stage, err := os.MkdirTemp(filepath.Dir(source), ".riti-template-publish-")
	if err != nil {
		return err
	}
	backup := filepath.Join(stage, "previous")
	published := false
	defer func() {
		if !published {
			if _, err := os.Lstat(backup); !os.IsNotExist(err) {
				fmt.Fprintln(c.log, "Previous source template catalog retained for recovery:", backup)
				return
			}
		}
		_ = os.RemoveAll(stage)
	}()
	destination := filepath.Join(stage, "templates")
	crdVersion := "template-" + version
	celVersion := filepath.Join("cel-envs", strings.TrimPrefix(version, "v"))
	if err := copyTree(source, destination, func(relative string, _ os.DirEntry) bool {
		return relative == manifestFile || relative == crdVersion || relative == celVersion
	}); err != nil {
		return err
	}
	for _, dir := range []string{crdVersion, celVersion} {
		if err := copyTree(filepath.Join(assets, dir), filepath.Join(destination, dir), nil); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(destination, manifestFile), data, 0o644); err != nil {
		return err
	}
	if err := os.Chmod(destination, info.Mode().Perm()); err != nil {
		return err
	}
	if err := publishSnapshot(destination, source, backup); err != nil {
		return fmt.Errorf("publish source templates: %w", err)
	}
	published = true
	fmt.Fprintf(c.log, "Published %s templates to %s\n", version, source)
	return nil
}
