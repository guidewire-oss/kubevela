/*
Copyright 2026 The KubeVela Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package spokecluster

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"gomodules.xyz/jsonpatch/v2"
	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/oam-dev/kubevela/apis/core.oam.dev/v1beta1"
	"github.com/oam-dev/kubevela/pkg/spokecluster/credential"
)

// awsProviderTemplate is the schema of the aws provider registration.
var awsProviderTemplate = chartAWSProviderTemplate()

// chartAWSProviderTemplate returns the template.cue the vela-core chart renders into the
// aws provider registration, read from the chart itself so the tests judge the schema
// that ships rather than a copy of it.
func chartAWSProviderTemplate() string {
	const path = "../../../../../charts/vela-core/templates/cluster-core/providers/aws.yaml"
	raw, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	const start, indent = "  template.cue: |\n", "    "
	text := string(raw)
	i := strings.Index(text, start)
	if i < 0 {
		panic("no template.cue in " + path)
	}
	var out []string
	for _, line := range strings.Split(text[i+len(start):], "\n") {
		if !strings.HasPrefix(line, indent) {
			break
		}
		out = append(out, strings.TrimPrefix(line, indent))
	}
	return strings.Join(out, "\n") + "\n"
}

// spokeClusterGVR mirrors v1beta1.SpokeClusterGVR as the metav1 type used on
// admission.Request.Resource.
var spokeClusterGVR = metav1.GroupVersionResource{
	Group:    v1beta1.SpokeClusterGVR.Group,
	Version:  v1beta1.SpokeClusterGVR.Version,
	Resource: v1beta1.SpokeClusterGVR.Resource,
}

// newSpokeClusterRequest marshals sc into an admission.Request with the given
// operation and the spokeclusters GVR, as the apiserver would send it.
func newSpokeClusterRequest(sc *v1beta1.SpokeCluster, op admissionv1.Operation) admission.Request {
	raw, err := json.Marshal(sc)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	return admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
		Resource:  spokeClusterGVR,
		Operation: op,
		Object:    runtime.RawExtension{Raw: raw},
	}}
}

// patchValue looks up a jsonpatch operation by path (add or replace, either
// is a valid outcome depending on whether the field was present in the raw
// request) and returns its value.
func patchValue(patches []jsonpatch.Operation, path string) interface{} {
	for _, p := range patches {
		if p.Path == path {
			return p.Value
		}
	}
	Fail(fmt.Sprintf("no patch found for path %s (patches: %+v)", path, patches))
	return nil
}

var _ = Describe("ValidatingHandler", func() {
	var handler *ValidatingHandler

	BeforeEach(func() {
		handler = &ValidatingHandler{Decoder: decoder, Client: fake.NewClientBuilder().WithScheme(testScheme).Build()}
	})

	It("allows a valid kubeconfig spoke on create", func() {
		req := newSpokeClusterRequest(validKubeconfigSpoke(), admissionv1.Create)
		resp := handler.Handle(context.Background(), req)
		gomega.Expect(resp.Allowed).To(gomega.BeTrue(), "response: %+v", resp.Result)
	})

	It("denies provision mode on create", func() {
		sc := validKubeconfigSpoke()
		sc.Spec.Mode = v1beta1.SpokeClusterModeProvision
		req := newSpokeClusterRequest(sc, admissionv1.Create)
		resp := handler.Handle(context.Background(), req)
		gomega.Expect(resp.Allowed).To(gomega.BeFalse())
	})

	It("bad-requests a mismatched resource GVR", func() {
		req := newSpokeClusterRequest(validKubeconfigSpoke(), admissionv1.Create)
		req.Resource = metav1.GroupVersionResource{Group: "core.oam.dev", Version: "v1beta1", Resource: "applications"}
		resp := handler.Handle(context.Background(), req)
		gomega.Expect(resp.Allowed).To(gomega.BeFalse())
	})

	It("admits delete without decoding", func() {
		req := newSpokeClusterRequest(validKubeconfigSpoke(), admissionv1.Delete)
		resp := handler.Handle(context.Background(), req)
		gomega.Expect(resp.Allowed).To(gomega.BeTrue(), "response: %+v", resp.Result)
	})

	It("denies a create that reuses another namespace's SpokeCluster name", func() {
		existing := validKubeconfigSpoke()
		existing.Namespace = "team-a"
		existing.Name = "shared-name"
		cli := fake.NewClientBuilder().WithScheme(testScheme).WithObjects(existing).Build()
		handler = &ValidatingHandler{Decoder: decoder, Client: cli}

		incoming := validKubeconfigSpoke()
		incoming.Namespace = "team-b"
		incoming.Name = "shared-name"
		req := newSpokeClusterRequest(incoming, admissionv1.Create)
		resp := handler.Handle(context.Background(), req)
		gomega.Expect(resp.Allowed).To(gomega.BeFalse())
		gomega.Expect(resp.Result.Message).To(gomega.ContainSubstring("unique cluster-wide"))
	})

	It("allows update of an existing SpokeCluster in its own namespace", func() {
		existing := validKubeconfigSpoke()
		cli := fake.NewClientBuilder().WithScheme(testScheme).WithObjects(existing).Build()
		handler = &ValidatingHandler{Decoder: decoder, Client: cli}

		req := newSpokeClusterRequest(existing, admissionv1.Update)
		resp := handler.Handle(context.Background(), req)
		gomega.Expect(resp.Allowed).To(gomega.BeTrue(), "response: %+v", resp.Result)
	})

	It("refuses a second AWS spoke that names a roleArn already in use", func() {
		// A shared role would let one tenant reach another tenant's spoke through
		// the hub's identity. The webhook reads roleArn from the provider config
		// (typed arm or generic form) and refuses a duplicate. The provider's
		// allowlist is the second control.
		existing := validAWSSpoke()
		existing.Name = "spoke-a"
		cli := fake.NewClientBuilder().WithScheme(testScheme).WithObjects(existing).Build()
		handler = &ValidatingHandler{Decoder: decoder, Client: cli}

		incoming := validAWSSpoke()
		incoming.Name = "spoke-b"
		incoming.Spec.Credential.AWS.ClusterName = "spoke-b"
		req := newSpokeClusterRequest(incoming, admissionv1.Create)
		resp := handler.Handle(context.Background(), req)
		gomega.Expect(resp.Allowed).To(gomega.BeFalse())
		gomega.Expect(resp.Result.Message).To(gomega.ContainSubstring("already used by SpokeCluster"))
	})

	Context("provider config", func() {
		const gatewayNS = "vela-system"

		registration := func(name, provider, template string) *corev1.ConfigMap {
			cm := &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      name,
					Namespace: gatewayNS,
					Labels:    map[string]string{credential.LabelKeyProviderRegistration: provider},
				},
				Data: map[string]string{
					"endpoint":         "https://provider-" + provider + "." + gatewayNS + ".svc:8443",
					"protocolVersions": "v1alpha1",
					"capabilities":     "credential,clusterInfo",
				},
			}
			if template != "" {
				cm.Data[credential.RegistrationKeyTemplate] = template
			}
			return cm
		}
		handlerWith := func(objs ...client.Object) *ValidatingHandler {
			return &ValidatingHandler{
				Decoder:          decoder,
				Client:           fake.NewClientBuilder().WithScheme(testScheme).WithObjects(objs...).Build(),
				GatewayNamespace: gatewayNS,
			}
		}
		handle := func(h *ValidatingHandler, sc *v1beta1.SpokeCluster) admission.Response {
			return h.Handle(context.Background(), newSpokeClusterRequest(sc, admissionv1.Create))
		}

		It("admits a provider spoke with a warning when the provider is not registered", func() {
			resp := handle(handlerWith(), validProviderSpoke())
			gomega.Expect(resp.Allowed).To(gomega.BeTrue(), "response: %+v", resp.Result)
			gomega.Expect(resp.Warnings).To(gomega.HaveLen(1))
			gomega.Expect(resp.Warnings[0]).To(gomega.ContainSubstring(`provider "aws" is not registered`))
			gomega.Expect(resp.Warnings[0]).To(gomega.ContainSubstring("ProviderNotRegistered"))
		})

		It("ignores a registration outside the gateway namespace", func() {
			elsewhere := registration("cluster-credential-plugin-aws", "aws", awsProviderTemplate)
			elsewhere.Namespace = "default"
			resp := handle(handlerWith(elsewhere), validProviderSpoke())
			gomega.Expect(resp.Allowed).To(gomega.BeTrue(), "response: %+v", resp.Result)
			gomega.Expect(resp.Warnings).To(gomega.HaveLen(1))
		})

		It("admits a provider spoke whose config fits the registered schema, with no warning", func() {
			resp := handle(handlerWith(registration("cluster-credential-plugin-aws", "aws", awsProviderTemplate)), validProviderSpoke())
			gomega.Expect(resp.Allowed).To(gomega.BeTrue(), "response: %+v", resp.Result)
			gomega.Expect(resp.Warnings).To(gomega.BeEmpty())
		})

		It("denies a provider spoke whose config does not fit the registered schema", func() {
			sc := validProviderSpoke()
			sc.Spec.Credential.Provider.Config = runtime.RawExtension{Raw: []byte(
				`{"clusterName":"spoke-b","region":"us-west-2","roleArn":"not-an-arn","externalId":"ext"}`)}
			resp := handle(handlerWith(registration("cluster-credential-plugin-aws", "aws", awsProviderTemplate)), sc)
			gomega.Expect(resp.Allowed).To(gomega.BeFalse())
			gomega.Expect(resp.Result.Message).To(gomega.ContainSubstring("spec.credential.provider.config"))
			gomega.Expect(resp.Result.Message).To(gomega.ContainSubstring(`does not match the schema of provider "aws"`))
			gomega.Expect(resp.Result.Message).To(gomega.ContainSubstring("roleArn"))
		})

		It("denies a provider spoke with a field the schema does not name", func() {
			sc := validProviderSpoke()
			sc.Spec.Credential.Provider.Config = runtime.RawExtension{Raw: []byte(
				`{"clusterName":"spoke-b","region":"us-west-2","roleArn":"arn:aws:iam::222222222222:role/vela-spoke-b","externalId":"ext","extra":true}`)}
			resp := handle(handlerWith(registration("cluster-credential-plugin-aws", "aws", awsProviderTemplate)), sc)
			gomega.Expect(resp.Allowed).To(gomega.BeFalse())
			gomega.Expect(resp.Result.Message).To(gomega.ContainSubstring("extra"))
		})

		It("checks only the registration of the named provider", func() {
			sc := validProviderSpoke()
			sc.Spec.Credential.Provider.Name = "test"
			sc.Spec.Credential.Provider.Config = runtime.RawExtension{Raw: []byte(`{"endpoint":"https://10.0.0.5:6443"}`)}
			resp := handle(handlerWith(
				registration("cluster-credential-plugin-aws", "aws", awsProviderTemplate),
				registration("cluster-credential-plugin-test", "test", "#ProviderConfig: {endpoint: string}\n"),
			), sc)
			gomega.Expect(resp.Allowed).To(gomega.BeTrue(), "response: %+v", resp.Result)
			gomega.Expect(resp.Warnings).To(gomega.BeEmpty())
		})

		It("checks the typed aws arm as provider aws", func() {
			h := handlerWith(registration("cluster-credential-plugin-aws", "aws", awsProviderTemplate))
			resp := handle(h, validAWSSpoke())
			gomega.Expect(resp.Allowed).To(gomega.BeTrue(), "response: %+v", resp.Result)
			gomega.Expect(resp.Warnings).To(gomega.BeEmpty())

			bad := validAWSSpoke()
			bad.Spec.Credential.AWS.RoleARN = "per-cluster-role"
			resp = handle(h, bad)
			gomega.Expect(resp.Allowed).To(gomega.BeFalse())
			gomega.Expect(resp.Result.Message).To(gomega.ContainSubstring("spec.credential.aws"))
			gomega.Expect(resp.Result.Message).To(gomega.ContainSubstring("roleArn"))
		})

		It("refuses an empty externalId in both spellings", func() {
			// The typed arm has always refused it in Go. The generic form has only the
			// registration's schema to go by, so the schema must refuse it too: an empty
			// external ID would assume the role without the confused-deputy guard.
			h := handlerWith(registration("cluster-credential-plugin-aws", "aws", awsProviderTemplate))

			typed := validAWSSpoke()
			typed.Spec.Credential.AWS.ExternalID = ""
			resp := handle(h, typed)
			gomega.Expect(resp.Allowed).To(gomega.BeFalse())
			gomega.Expect(resp.Result.Message).To(gomega.ContainSubstring("externalId"))

			for _, field := range []string{"externalId", "clusterName", "region"} {
				config := map[string]string{
					"clusterName": "atmos-spoke-b", "region": "us-west-2",
					"roleArn": "arn:aws:iam::222222222222:role/vela-spoke-b", "externalId": "ext",
				}
				config[field] = ""
				raw, err := json.Marshal(config)
				gomega.Expect(err).NotTo(gomega.HaveOccurred())
				generic := validProviderSpoke()
				generic.Spec.Credential.Provider.Config = runtime.RawExtension{Raw: raw}
				resp = handle(h, generic)
				gomega.Expect(resp.Allowed).To(gomega.BeFalse(), "empty %s must be refused", field)
				gomega.Expect(resp.Result.Message).To(gomega.ContainSubstring("spec.credential.provider.config"))
				gomega.Expect(resp.Result.Message).To(gomega.ContainSubstring(field))
			}
		})

		It("warns for the typed aws arm when the aws provider is not registered", func() {
			resp := handle(handlerWith(), validAWSSpoke())
			gomega.Expect(resp.Allowed).To(gomega.BeTrue(), "response: %+v", resp.Result)
			gomega.Expect(resp.Warnings).To(gomega.HaveLen(1))
		})

		It("admits with a warning when two registrations claim the provider", func() {
			resp := handle(handlerWith(
				registration("cluster-credential-plugin-aws", "aws", awsProviderTemplate),
				registration("another-aws", "aws", awsProviderTemplate),
			), validProviderSpoke())
			gomega.Expect(resp.Allowed).To(gomega.BeTrue(), "response: %+v", resp.Result)
			gomega.Expect(resp.Warnings).To(gomega.HaveLen(1))
			gomega.Expect(resp.Warnings[0]).To(gomega.ContainSubstring("has 2 registrations"))
		})

		It("admits with a warning when the registration has no usable schema", func() {
			for _, template := range []string{"", "#ProviderConfig: {", "parameter: {}\n"} {
				resp := handle(handlerWith(registration("cluster-credential-plugin-aws", "aws", template)), validProviderSpoke())
				gomega.Expect(resp.Allowed).To(gomega.BeTrue(), "template %q: %+v", template, resp.Result)
				gomega.Expect(resp.Warnings).To(gomega.HaveLen(1), "template %q", template)
				gomega.Expect(resp.Warnings[0]).To(gomega.ContainSubstring("was not checked at admission"))
			}
		})

		It("does not look up a registration for the built-in kubeconfig provider", func() {
			// No registration at all: a provider spoke would get a warning here.
			resp := handle(handlerWith(), validGenericKubeconfigSpoke())
			gomega.Expect(resp.Allowed).To(gomega.BeTrue(), "response: %+v", resp.Result)
			gomega.Expect(resp.Warnings).To(gomega.BeEmpty())

			// A ConfigMap that claims the reserved name is never consulted, even with a
			// schema the config would fail.
			squatter := registration("cluster-credential-plugin-kubeconfig", "kubeconfig", "#ProviderConfig: {impossible: int}\n")
			resp = handle(handlerWith(squatter), validGenericKubeconfigSpoke())
			gomega.Expect(resp.Allowed).To(gomega.BeTrue(), "response: %+v", resp.Result)
			gomega.Expect(resp.Warnings).To(gomega.BeEmpty())
		})

		It("denies a generic kubeconfig spoke with a cross-namespace secretRef", func() {
			sc := validGenericKubeconfigSpoke()
			setProviderConfig(`{"secretRef":{"name":"spoke-a-kubeconfig","namespace":"other-ns"}}`)(sc)
			resp := handle(handlerWith(), sc)
			gomega.Expect(resp.Allowed).To(gomega.BeFalse())
			gomega.Expect(resp.Result.Message).To(gomega.ContainSubstring("spec.credential.provider.config.secretRef.namespace"))
			gomega.Expect(resp.Result.Message).To(gomega.ContainSubstring("cross-namespace secretRef is not permitted"))
		})

		It("does not look up a registration for a kubeconfig spoke", func() {
			resp := handle(handlerWith(), validKubeconfigSpoke())
			gomega.Expect(resp.Allowed).To(gomega.BeTrue(), "response: %+v", resp.Result)
			gomega.Expect(resp.Warnings).To(gomega.BeEmpty())
		})
	})
})

var _ = Describe("MutatingHandler", func() {
	It("defaults secretRef.key and returns it as a JSON patch", func() {
		handler := &MutatingHandler{Decoder: decoder}

		sc := validKubeconfigSpoke()
		sc.Spec.Credential.Kubeconfig.SecretRef.Key = ""

		req := newSpokeClusterRequest(sc, admissionv1.Create)
		resp := handler.Handle(context.Background(), req)

		gomega.Expect(resp.Allowed).To(gomega.BeTrue(), "response: %+v", resp.Result)
		gomega.Expect(patchValue(resp.Patches, "/spec/credential/kubeconfig/secretRef/key")).To(gomega.Equal(defaultSecretKey))

		// mode, probe knobs, and deletionPolicy are left to the CRD schema
		// defaults, so the mutating webhook must not patch them.
		for _, p := range resp.Patches {
			gomega.Expect(p.Path).NotTo(gomega.BeElementOf(
				"/spec/mode", "/spec/probeIntervalSeconds", "/spec/probeTimeoutSeconds", "/spec/deletionPolicy"))
		}
	})

	It("preserves an explicitly set zero-value field instead of stripping it", func() {
		handler := &MutatingHandler{Decoder: decoder}

		// probeIntervalSeconds: 0 is explicitly set in the raw request. It is
		// invalid (schema minimum is 10) and must reach schema validation intact,
		// not be silently stripped by the mutating webhook (which would let schema
		// defaulting mask it). Built as raw JSON because the struct's omitempty tag
		// drops the zero before it could reach the handler.
		raw := []byte(`{"apiVersion":"core.oam.dev/v1beta1","kind":"SpokeCluster",` +
			`"metadata":{"name":"sc","namespace":"default"},` +
			`"spec":{"probeIntervalSeconds":0,"credential":{"type":"kubeconfig",` +
			`"kubeconfig":{"secretRef":{"name":"n"}}}}}`)
		req := admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
			Resource:  spokeClusterGVR,
			Operation: admissionv1.Create,
			Object:    runtime.RawExtension{Raw: raw},
		}}

		resp := handler.Handle(context.Background(), req)

		gomega.Expect(resp.Allowed).To(gomega.BeTrue(), "response: %+v", resp.Result)
		// The key is still defaulted...
		gomega.Expect(patchValue(resp.Patches, "/spec/credential/kubeconfig/secretRef/key")).To(gomega.Equal(defaultSecretKey))
		// ...but probeIntervalSeconds is never touched, so the explicit 0 survives
		// for the apiserver's schema minimum to reject.
		for _, p := range resp.Patches {
			gomega.Expect(p.Path).NotTo(gomega.Equal("/spec/probeIntervalSeconds"),
				"mutating webhook must not strip an explicitly set probeIntervalSeconds")
		}
	})
})
