// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package dataplane

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
)

var _ = Describe("Plane spec validation", func() {
	inlineCA := openritiv1alpha1.ClusterAgentConfig{
		ClientCA: openritiv1alpha1.ValueFrom{Value: "test-ca-cert"},
	}
	caFromSecret := func(namespace string) openritiv1alpha1.ClusterAgentConfig {
		return openritiv1alpha1.ClusterAgentConfig{
			ClientCA: openritiv1alpha1.ValueFrom{
				SecretKeyRef: &openritiv1alpha1.SecretKeyReference{Name: "agent-ca", Namespace: namespace, Key: "ca.crt"},
			},
		}
	}
	dataPlane := func(spec openritiv1alpha1.DataPlaneSpec) client.Object {
		return &openritiv1alpha1.DataPlane{
			ObjectMeta: metav1.ObjectMeta{Name: "xv-dataplane", Namespace: "default"},
			Spec:       spec,
		}
	}
	externalGateway := func(endpoint openritiv1alpha1.GatewayEndpointSpec) openritiv1alpha1.GatewaySpec {
		endpoint.Name = "gateway-default"
		endpoint.Namespace = "openriti-data-plane"
		return openritiv1alpha1.GatewaySpec{Ingress: &openritiv1alpha1.GatewayNetworkSpec{External: &endpoint}}
	}
	dataPlaneWithHost := func(host string) client.Object {
		return dataPlane(openritiv1alpha1.DataPlaneSpec{
			ClusterAgent: inlineCA,
			Gateway: externalGateway(openritiv1alpha1.GatewayEndpointSpec{
				HTTP: &openritiv1alpha1.GatewayListenerSpec{Host: host, Port: 80},
			}),
		})
	}
	clusterPlanes := func(agent openritiv1alpha1.ClusterAgentConfig) []client.Object {
		meta := metav1.ObjectMeta{Name: "xv-cluster-plane"}
		return []client.Object{
			&openritiv1alpha1.ClusterDataPlane{
				ObjectMeta: meta,
				Spec:       openritiv1alpha1.ClusterDataPlaneSpec{PlaneID: "prod-cluster", ClusterAgent: agent},
			},
			&openritiv1alpha1.ClusterWorkflowPlane{
				ObjectMeta: meta,
				Spec:       openritiv1alpha1.ClusterWorkflowPlaneSpec{PlaneID: "prod-cluster", ClusterAgent: agent},
			},
			&openritiv1alpha1.ClusterObservabilityPlane{
				ObjectMeta: meta,
				Spec: openritiv1alpha1.ClusterObservabilityPlaneSpec{
					PlaneID: "prod-cluster", ClusterAgent: agent, ObserverURL: "http://observer.example.com",
				},
			},
		}
	}

	expectAdmitted := func(obj client.Object) {
		GinkgoHelper()
		Expect(k8sClient.Create(ctx, obj, client.DryRunAll)).To(Succeed())
	}
	expectRejected := func(obj client.Object, message string) {
		GinkgoHelper()
		Expect(k8sClient.Create(ctx, obj, client.DryRunAll)).To(MatchError(ContainSubstring(message)))
	}

	Context("clientCA", func() {
		const exactlyOne = "set exactly one of value or secretKeyRef"

		It("rejects an empty clientCA", func() {
			expectRejected(dataPlane(openritiv1alpha1.DataPlaneSpec{}), exactlyOne)
		})

		It("rejects value and secretKeyRef together", func() {
			agent := caFromSecret("")
			agent.ClientCA.Value = "test-ca-cert"
			expectRejected(dataPlane(openritiv1alpha1.DataPlaneSpec{ClusterAgent: agent}), exactlyOne)
		})

		It("admits a namespaced plane with a secretKeyRef that has no namespace", func() {
			expectAdmitted(dataPlane(openritiv1alpha1.DataPlaneSpec{ClusterAgent: caFromSecret("")}))
		})

		It("requires secretKeyRef.namespace on cluster-scoped planes", func() {
			for _, plane := range clusterPlanes(caFromSecret("")) {
				expectRejected(plane, "clientCA.secretKeyRef.namespace is required for cluster-scoped planes")
			}
			for _, plane := range clusterPlanes(caFromSecret("openriti-control-plane")) {
				expectAdmitted(plane)
			}
			for _, plane := range clusterPlanes(inlineCA) {
				expectAdmitted(plane)
			}
		})
	})

	It("rejects an empty secretStoreRef name", func() {
		expectRejected(dataPlane(openritiv1alpha1.DataPlaneSpec{
			ClusterAgent:   inlineCA,
			SecretStoreRef: &openritiv1alpha1.SecretStoreRef{},
		}), "spec.secretStoreRef.name")
	})

	Context("gateway", func() {
		It("rejects an endpoint without listeners on a DataPlane and an Environment", func() {
			gateway := externalGateway(openritiv1alpha1.GatewayEndpointSpec{})
			const noListener = "at least one of http, https or tls must be set"
			expectRejected(dataPlane(openritiv1alpha1.DataPlaneSpec{ClusterAgent: inlineCA, Gateway: gateway}), noListener)
			expectRejected(&openritiv1alpha1.Environment{
				ObjectMeta: metav1.ObjectMeta{Name: "xv-environment", Namespace: "default"},
				Spec:       openritiv1alpha1.EnvironmentSpec{Gateway: gateway},
			}, noListener)
		})

		It("admits an endpoint with only a TLS listener", func() {
			expectAdmitted(dataPlane(openritiv1alpha1.DataPlaneSpec{
				ClusterAgent: inlineCA,
				Gateway: externalGateway(openritiv1alpha1.GatewayEndpointSpec{
					TLS: &openritiv1alpha1.GatewayListenerSpec{Host: "apps.example.com", Port: 8443},
				}),
			}))
		})

		DescribeTable("rejects a listener host that is not a hostname",
			func(host string) {
				expectRejected(dataPlaneWithHost(host), "spec.gateway.ingress.external.http.host")
			},
			Entry("empty", ""),
			Entry("URL", "http://apps.example.com"),
			Entry("space", "apps example.com"),
			Entry("port", "apps.example.com:8080"),
			Entry("wildcard", "*.apps.example.com"),
			Entry("empty label", "apps..example.com"),
		)

		DescribeTable("admits a hostname",
			func(host string) { expectAdmitted(dataPlaneWithHost(host)) },
			Entry("domain", "apps.example.com"),
			Entry("single label", "localhost"),
			Entry("nip.io address", "10.0.0.1.nip.io"),
			Entry("hyphens and digits", "dp-1.eu-west-1.example.com"),
		)
	})
})
