// Copyright 2025 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

// Package templates carries the versioned OpenChoreo CRD schemas that the
// linter validates against.
//
// The files live in their own directory rather than inside the Go package that
// reads them so that `make lint-schemas` can package them from config/crd/bases
// and so they stay greppable and diffable on their own. That placement costs
// the obvious thing: a //go:embed directive can only reach files inside its own
// package directory, so the embed has to live here rather than in
// tools/language-server/lint/ruleengine/template, which consumes FS.
package templates

import "embed"

// FS holds the template assets present in the build workspace, plus the manifest that
// records which versions exist and which is the latest. Release builds prepare
// an isolated workspace with only the release version; historical Git assets
// are preserved in the original checkout.
//
// The manifest is template-version.json and each version is a template-v*/
// subdirectory of CRD YAML files produced by the release template generator.
//
//go:embed template-version.json template-v*/*.yaml cel-envs/*/*.json
var FS embed.FS
