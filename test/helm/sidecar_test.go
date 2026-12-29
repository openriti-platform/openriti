// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package helm

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

const (
	extraFilesVolume = "extra-files"
	configChecksum   = "checksum/config"
)

// sidecarComponents are the components whose pods take a sidecar, by values key.
var sidecarComponents = map[string]struct{ chart, name string }{
	"observer":    {observabilityPlaneChart, "observer"},
	"rca":         {observabilityPlaneChart, "sre-agent"},
	"finOpsAgent": {observabilityPlaneChart, "finops-agent"},
	"backstage":   {controlPlaneChart, "backstage"},
}

// sidecarBaseValues is an install with both agents turned on.
var sidecarBaseValues = map[string][]string{
	controlPlaneChart: {"--values", "../../install/k3d/single-cluster/values-cp.yaml"},
	observabilityPlaneChart: {
		"--values", "../../install/k3d/single-cluster/values-op.yaml",
		"--set", "rca.enabled=true,rca.secretName=rca,rca.observerApiUrl=http://observer:8080",
		"--set", "finOpsAgent.enabled=true,finOpsAgent.secretName=finops",
		"--set", "finOpsAgent.opencostMcpServerUrl=http://opencost:8081",
	},
}

type renderedChart struct {
	deployments map[string]appsv1.Deployment
	configMaps  map[string]corev1.ConfigMap
}

// renderWithSettings renders a chart with settings under the given values key.
// The test is skipped when helm is not installed.
func renderWithSettings(t *testing.T, chart, key string, settings map[string]any) renderedChart {
	t.Helper()

	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm is not installed; skipping the rendered chart check")
	}

	values, err := yaml.Marshal(map[string]any{key: settings})
	if err != nil {
		t.Fatal(err)
	}
	valuesFile := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(valuesFile, values, 0o600); err != nil {
		t.Fatal(err)
	}

	args := slices.Concat([]string{"template", "openriti", chart}, sidecarBaseValues[chart], []string{"--values", valuesFile})
	var stderr bytes.Buffer
	cmd := exec.CommandContext(t.Context(), helm, args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("failed to render %s: %v\n%s", chart, err, stderr.String())
	}

	rendered := renderedChart{map[string]appsv1.Deployment{}, map[string]corev1.ConfigMap{}}
	docs := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(out)))
	for {
		doc, err := docs.Read()
		if errors.Is(err, io.EOF) {
			return rendered
		}
		if err != nil {
			t.Fatalf("failed to split the rendered objects: %v", err)
		}
		var meta metav1.PartialObjectMetadata
		if err := yaml.Unmarshal(doc, &meta); err != nil {
			t.Fatalf("failed to parse a rendered object: %v\n%s", err, doc)
		}
		switch meta.Kind {
		case "Deployment":
			rendered.deployments[meta.Name] = decodeStrict[appsv1.Deployment](t, doc)
		case "ConfigMap":
			rendered.configMaps[meta.Name] = decodeStrict[corev1.ConfigMap](t, doc)
		}
	}
}

// decodeStrict fails on unknown and duplicate fields, which a wrongly indented
// template can produce.
func decodeStrict[T any](t *testing.T, doc []byte) T {
	t.Helper()
	var obj T
	if err := yaml.UnmarshalStrict(doc, &obj); err != nil {
		t.Fatalf("failed to decode a rendered object: %v\n%s", err, doc)
	}
	return obj
}

func containsEqual[T any](items []T, want T) bool {
	return slices.ContainsFunc(items, func(item T) bool { return cmp.Equal(want, item) })
}

// TestSidecar_SettingsReachThePod checks every setting a sidecar needs.
func TestSidecar_SettingsReachThePod(t *testing.T) {
	for key, component := range sidecarComponents {
		t.Run(key, func(t *testing.T) {
			sidecar := corev1.Container{Name: "sidecar", Image: "sidecar:1"}
			volume := corev1.Volume{Name: "shared"}
			mount := corev1.VolumeMount{Name: "shared", MountPath: "/shared"}
			rendered := renderWithSettings(t, component.chart, key, map[string]any{
				"initContainers":    []any{map[string]any{"name": sidecar.Name, "image": sidecar.Image}},
				"extraFiles":        map[string]any{"config.yaml": "a: b\n"},
				"extraVolumes":      []any{map[string]any{"name": volume.Name}},
				"extraVolumeMounts": []any{map[string]any{"name": mount.Name, "mountPath": mount.MountPath}},
				"podLabels":         map[string]any{"example.com/label": "l"},
				"podAnnotations":    map[string]any{"example.com/annotation": "a"},
			})

			pod := rendered.deployments[component.name].Spec.Template
			if diff := cmp.Diff([]corev1.Container{sidecar}, pod.Spec.InitContainers); diff != "" {
				t.Errorf("init containers (-want +got):\n%s", diff)
			}
			filesVolume := corev1.Volume{Name: extraFilesVolume, VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{
					LocalObjectReference: corev1.LocalObjectReference{Name: component.name + "-extra-files"},
				},
			}}
			for _, want := range []corev1.Volume{volume, filesVolume} {
				if !containsEqual(pod.Spec.Volumes, want) {
					t.Errorf("volume %+v is missing from %+v", want, pod.Spec.Volumes)
				}
			}
			if !containsEqual(pod.Spec.Containers[0].VolumeMounts, mount) {
				t.Errorf("mount %+v is missing from %+v", mount, pod.Spec.Containers[0].VolumeMounts)
			}
			if pod.Labels["example.com/label"] != "l" || pod.Annotations["example.com/annotation"] != "a" {
				t.Errorf("pod label or annotation is missing: %v, %v", pod.Labels, pod.Annotations)
			}
		})
	}
}

// TestSidecar_NothingByDefault checks that the empty defaults add nothing.
func TestSidecar_NothingByDefault(t *testing.T) {
	for key, component := range sidecarComponents {
		t.Run(key, func(t *testing.T) {
			rendered := renderWithSettings(t, component.chart, key, map[string]any{})

			pod := rendered.deployments[component.name].Spec.Template
			if len(pod.Spec.Containers) == 0 {
				t.Fatalf("Deployment %s is not rendered", component.name)
			}
			if len(pod.Spec.InitContainers) != 0 {
				t.Errorf("unexpected init containers: %+v", pod.Spec.InitContainers)
			}
			if slices.ContainsFunc(pod.Spec.Volumes, func(v corev1.Volume) bool { return v.Name == extraFilesVolume }) {
				t.Error("unexpected extra-files volume")
			}
			if _, ok := rendered.configMaps[component.name+"-extra-files"]; ok {
				t.Error("unexpected extra-files ConfigMap")
			}
		})
	}
}

// TestExtraFiles_KeepTheirContent checks that text comes back exactly as
// written, and that YAML values keep a trailing block string's newline. Each
// file is also rendered alone, because Helm trims the end of a manifest and
// another file after it would hide that.
func TestExtraFiles_KeepTheirContent(t *testing.T) {
	files := map[string]any{
		"indented.txt":         "  indented\n{{ .Token }}\n",
		"no-final-newline.txt": "x",
		"blank-lines.txt":      "x\n\n\n",
		"empty.txt":            "",
		"object.yaml":          map[string]any{"list": []any{"x"}, "template": "line one\nline two\n"},
	}
	cases := map[string]map[string]any{"together": files}
	for name, content := range files {
		cases[name] = map[string]any{name: content}
	}

	for key, component := range sidecarComponents {
		for name, want := range cases {
			t.Run(key+"/"+name, func(t *testing.T) {
				rendered := renderWithSettings(t, component.chart, key, map[string]any{"extraFiles": want})

				got := map[string]any{}
				for file, content := range rendered.configMaps[component.name+"-extra-files"].Data {
					got[file] = content
					if _, isText := want[file].(string); !isText {
						var object map[string]any
						if err := yaml.Unmarshal([]byte(content), &object); err != nil {
							t.Fatalf("%s is not valid YAML: %v\n%s", file, err, content)
						}
						got[file] = object
					}
				}
				if diff := cmp.Diff(want, got); diff != "" {
					t.Errorf("files (-want +got):\n%s", diff)
				}
			})
		}
	}
}

// TestExtraFiles_ChangeRestartsOnlyItsComponent compares the pod annotation
// that makes a Deployment roll out.
func TestExtraFiles_ChangeRestartsOnlyItsComponent(t *testing.T) {
	for key, component := range sidecarComponents {
		t.Run(key, func(t *testing.T) {
			checksums := func(content string) map[string]string {
				sums := map[string]string{}
				settings := map[string]any{"extraFiles": map[string]any{"config.yaml": content}}
				for name, d := range renderWithSettings(t, component.chart, key, settings).deployments {
					sums[name] = d.Spec.Template.Annotations[configChecksum]
				}
				return sums
			}
			before, after := checksums("a"), checksums("b")

			if before[component.name] == "" || before[component.name] == after[component.name] {
				t.Errorf("the checksum of %s did not change: %q", component.name, after[component.name])
			}
			delete(before, component.name)
			delete(after, component.name)
			if diff := cmp.Diff(before, after); diff != "" {
				t.Errorf("other Deployments changed (-before +after):\n%s", diff)
			}
		})
	}
}

// TestBackstageDeployment_PostgresPasswordOptional checks that the pod can
// start without the key, for logins that use a password file.
func TestBackstageDeployment_PostgresPasswordOptional(t *testing.T) {
	rendered := renderWithSettings(t, controlPlaneChart, "backstage", map[string]any{
		"database": map[string]any{"type": "postgresql"},
	})

	for _, env := range rendered.deployments["backstage"].Spec.Template.Spec.Containers[0].Env {
		if env.Name == "POSTGRES_PASSWORD" {
			if ref := env.ValueFrom.SecretKeyRef; ref.Optional == nil || !*ref.Optional {
				t.Error("postgres-password must be optional")
			}
			return
		}
	}
	t.Error("the backstage container has no POSTGRES_PASSWORD")
}
