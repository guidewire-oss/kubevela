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

package v1beta1

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

// splitYAMLDocuments splits a multi-document YAML file (separated by "---")
// into its individual document strings.
func splitYAMLDocuments(t GinkgoTInterface, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)

	var docs []string
	for _, doc := range strings.Split(string(raw), "\n---\n") {
		if strings.TrimSpace(doc) != "" {
			docs = append(docs, doc)
		}
	}
	return docs
}

// Every envtest spec in this package shares one control plane. Starting a
// kube-apiserver and etcd takes the better part of a minute, and nothing any spec
// does needs isolation from the others: they use distinct object names inside one
// namespace.
//
// ContinueOnFailure because Ordered otherwise skips the remaining specs once one
// fails, and these specs are independent. Without it a changed example document
// failing InstallAndApply would silently take the CEL rejection coverage with it.
var _ = Describe("SpokeClusterCRD envtest", Ordered, ContinueOnFailure, func() {
	var (
		cfg       *rest.Config
		k8sClient client.Client
	)

	// The suite's BeforeSuite starts one control plane with the SpokeCluster CRD.
	// These specs reuse it rather than starting a second one.
	BeforeAll(func() {
		r := require.New(GinkgoT())
		if os.Getenv("KUBEBUILDER_ASSETS") == "" {
			Skip("KUBEBUILDER_ASSETS not set; skipping envtest specs")
		}
		cfg, k8sClient = admissionCfg, admissionK8sClient
		for _, ns := range []string{"vela-system", "team-a", "tenant-a"} {
			r.NoError(k8sClient.Create(context.Background(), &corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{Name: ns},
			}))
		}
	})

	// Installs the generated SpokeCluster CRD, applies both worked examples, and
	// retrieves them back (Requirement 1, criterion 1; Requirement 7, criterion 1).
	It("InstallAndApply", func() {
		t := GinkgoT()
		r := require.New(t)
		ctx := context.Background()

		// The installed CRD must be namespaced: kubectl get spokeclusters lists
		// within a namespace, not cluster-wide (Requirement 1, criterion 3).
		disco, err := discovery.NewDiscoveryClientForConfig(cfg)
		r.NoError(err)
		resources, err := disco.ServerResourcesForGroupVersion(SchemeGroupVersion.String())
		r.NoError(err)
		var found bool
		for _, res := range resources.APIResources {
			if res.Name == "spokeclusters" {
				found = true
				r.True(res.Namespaced, "spokeclusters must be namespaced")
			}
		}
		r.True(found, "spokeclusters resource must be registered with the API server")

		const dir = "../../../docs/examples/spokecluster-connect/"

		// Static kubeconfig example: the source Secrets plus the minimal
		// SpokeCluster that references the first of them.
		for _, doc := range splitYAMLDocuments(t, dir+"00-credential-secret-kubeconfig.yaml") {
			secret := &corev1.Secret{}
			r.NoError(yaml.Unmarshal([]byte(doc), secret))
			r.NoError(k8sClient.Create(ctx, secret))
		}

		kubeconfigDocs := splitYAMLDocuments(t, dir+"01-spokecluster-kubeconfig-minimal.yaml")
		r.Len(kubeconfigDocs, 1)
		kubeconfigCluster := &SpokeCluster{}
		r.NoError(yaml.Unmarshal([]byte(kubeconfigDocs[0]), kubeconfigCluster))
		r.NoError(k8sClient.Create(ctx, kubeconfigCluster))

		gotKubeconfig := &SpokeCluster{}
		r.NoError(k8sClient.Get(ctx, types.NamespacedName{Name: "spoke-minimal", Namespace: "team-a"}, gotKubeconfig))
		r.Equal(CredentialTypeKubeconfig, gotKubeconfig.Spec.Credential.Type)
		r.Equal("spoke-kubeconfig", gotKubeconfig.Spec.Credential.Kubeconfig.SecretRef.Name)

		// Provider examples: the two AWS spokes, and the fake provider used on k3d.
		// Their configs have different fields, and all must come back as written:
		// the schema keeps unknown fields under credentialProvider.config.
		for file, want := range map[string]struct {
			names           []string
			provider, field string
		}{
			"03-spokecluster-aws.yaml":               {[]string{"spoke-a", "spoke-b"}, "aws", "roleArn"},
			"90-spokecluster-provider-test-k3d.yaml": {[]string{"k3d-fake-spoke"}, "fake", "clusterName"},
		} {
			docs := splitYAMLDocuments(t, dir+file)
			r.Len(docs, len(want.names), file)
			for i, doc := range docs {
				providerCluster := &SpokeCluster{}
				r.NoError(yaml.Unmarshal([]byte(doc), providerCluster), file)
				r.NoError(k8sClient.Create(ctx, providerCluster), file)

				got := &SpokeCluster{}
				r.NoError(k8sClient.Get(ctx, types.NamespacedName{Name: want.names[i], Namespace: "vela-system"}, got), file)
				r.Equal(CredentialTypeCredentialProvider, got.Spec.Credential.Type)
				r.Equal(want.provider, got.Spec.Credential.CredentialProvider.Name)
				config := map[string]interface{}{}
				r.NoError(json.Unmarshal(got.Spec.Credential.CredentialProvider.Config.Raw, &config))
				r.Contains(config, want.field, "%s: credentialProvider.config must not be pruned", file)
			}
		}

		// kubectl get spokeclusters must list all of them, cluster-wide retrieval
		// within the namespace (Requirement 1, criterion 1).
		list := &SpokeClusterList{}
		r.NoError(k8sClient.List(ctx, list, client.InNamespace("vela-system")))
		r.Len(list.Items, 3)
	})

	// Every SpokeCluster in the examples must pass the CRD schema and CEL, and every
	// case in 08-invalid-examples.yaml that the API server itself enforces must fail.
	// Documents are sent as written (unstructured), so an unknown field is not
	// silently dropped. Dry-run, with a prefix so names never clash with InstallAndApply.
	It("ExamplesMatchTheCRD", func() {
		t := GinkgoT()
		r := require.New(t)
		ctx := context.Background()
		// Cases 7, 11 and 16 to 18 are refused by the webhook only.
		webhookOnly := map[string]bool{
			"invalid-cross-ns-secret":            true,
			"invalid-provider-config":            true,
			"invalid-setting-not-duration":       true,
			"invalid-setting-too-short":          true,
			"invalid-setting-negative-retention": true,
		}
		const dir = "../../../docs/examples/spokecluster-connect/"
		files, err := os.ReadDir(dir)
		r.NoError(err)
		var accepted, rejected int
		for _, f := range files {
			if !strings.HasSuffix(f.Name(), ".yaml") {
				continue
			}
			for _, doc := range splitYAMLDocuments(t, dir+f.Name()) {
				obj := &unstructured.Unstructured{}
				r.NoError(yaml.Unmarshal([]byte(doc), &obj.Object), f.Name())
				if obj.GetKind() != "SpokeCluster" {
					continue
				}
				name := obj.GetName()
				invalid := f.Name() == "08-invalid-examples.yaml"
				// Valid examples get a prefix so they cannot clash with the objects
				// InstallAndApply created. Invalid ones keep their names: cases 12
				// and 13 are about the name itself, and a prefix would make them valid.
				if !invalid {
					obj.SetName("example-" + name)
				}
				err := k8sClient.Create(ctx, obj, client.DryRunAll)
				if invalid && !webhookOnly[name] {
					r.Error(err, "%s: %s must be refused by the API server", f.Name(), name)
					rejected++
					continue
				}
				r.NoError(err, "%s: %s", f.Name(), name)
				accepted++
			}
		}
		r.Equal(13, rejected, "08-invalid-examples.yaml cases refused by the API server")
		r.Positive(accepted)
	})

	// The CEL rules have to be exercised against a real API server, because that is
	// the thing evaluating them. No webhook runs here, which is the point: with the
	// webhook off, or failing open while a fresh install waits for vela-cluster-core
	// to serve it, these rejections are what is enforced at apply time.
	It("CELRejectsInvalidSpecs", func() {
		t := GinkgoT()
		r := require.New(t)
		ctx := context.Background()

		kubeconfigArm := func() *KubeconfigCredential {
			return &KubeconfigCredential{SecretRef: SecretKeyRef{Name: "some-kubeconfig"}}
		}
		providerArm := func(name string) *CredentialProviderCredential {
			return &CredentialProviderCredential{Name: name, Config: &runtime.RawExtension{Raw: []byte(`{"anything":"goes"}`)}}
		}

		cases := []struct {
			name string
			want string
			spec SpokeClusterSpec
		}{
			{
				name: "arm-does-not-match-type",
				want: "when type is 'kubeconfig'",
				spec: SpokeClusterSpec{
					Mode:       SpokeClusterModeConnect,
					Credential: CredentialSpec{Type: CredentialTypeKubeconfig, CredentialProvider: providerArm("aws")},
				},
			},
			{
				name: "no-arm-at-all",
				want: "when type is 'credentialProvider'",
				spec: SpokeClusterSpec{
					Mode:       SpokeClusterModeConnect,
					Credential: CredentialSpec{Type: CredentialTypeCredentialProvider},
				},
			},
			{
				name: "two-arms-set",
				want: "credentialProvider must not be set",
				spec: SpokeClusterSpec{
					Mode: SpokeClusterModeConnect,
					Credential: CredentialSpec{
						Type: CredentialTypeKubeconfig, Kubeconfig: kubeconfigArm(), CredentialProvider: providerArm("aws"),
					},
				},
			},
			{
				name: "provider-type-with-another-arm",
				want: "when type is 'credentialProvider'",
				spec: SpokeClusterSpec{
					Mode: SpokeClusterModeConnect,
					Credential: CredentialSpec{
						Type: CredentialTypeCredentialProvider, CredentialProvider: providerArm("aws"), Kubeconfig: kubeconfigArm(),
					},
				},
			},
			{
				name: "removed-type-aws",
				want: "spec.credential.type",
				spec: SpokeClusterSpec{
					Mode:       SpokeClusterModeConnect,
					Credential: CredentialSpec{Type: CredentialType("aws"), CredentialProvider: providerArm("aws")},
				},
			},
			{
				name: "provider-name-not-a-dns-label",
				want: "spec.credential.credentialProvider.name",
				spec: SpokeClusterSpec{
					Mode:       SpokeClusterModeConnect,
					Credential: CredentialSpec{Type: CredentialTypeCredentialProvider, CredentialProvider: providerArm("AWS_East")},
				},
			},
			{
				name: "provider-name-empty",
				want: "spec.credential.credentialProvider.name",
				spec: SpokeClusterSpec{
					Mode:       SpokeClusterModeConnect,
					Credential: CredentialSpec{Type: CredentialTypeCredentialProvider, CredentialProvider: providerArm("")},
				},
			},
			{
				name: "provider-name-kubeconfig-is-reserved",
				want: "kubeconfig is reserved",
				spec: SpokeClusterSpec{
					Mode:       SpokeClusterModeConnect,
					Credential: CredentialSpec{Type: CredentialTypeCredentialProvider, CredentialProvider: providerArm("kubeconfig")},
				},
			},
			{
				name: "provider-config-not-an-object",
				want: "spec.credential.credentialProvider.config",
				spec: SpokeClusterSpec{
					Mode: SpokeClusterModeConnect,
					Credential: CredentialSpec{Type: CredentialTypeCredentialProvider, CredentialProvider: &CredentialProviderCredential{
						Name: "aws", Config: &runtime.RawExtension{Raw: []byte(`"a string"`)},
					}},
				},
			},
			{
				name: "config-source-with-both-refs",
				want: "exactly one of configMapRef and secretRef",
				spec: SpokeClusterSpec{
					Mode: SpokeClusterModeConnect,
					Credential: CredentialSpec{Type: CredentialTypeCredentialProvider, CredentialProvider: &CredentialProviderCredential{
						Name: "aws", ConfigFrom: []ConfigSource{{ConfigMapRef: &ConfigKeyRef{Name: "a"}, SecretRef: &ConfigKeyRef{Name: "b"}}},
					}},
				},
			},
			{
				name: "config-source-with-no-ref",
				want: "exactly one of configMapRef and secretRef",
				spec: SpokeClusterSpec{
					Mode: SpokeClusterModeConnect,
					Credential: CredentialSpec{Type: CredentialTypeCredentialProvider, CredentialProvider: &CredentialProviderCredential{
						Name: "aws", ConfigFrom: []ConfigSource{{}},
					}},
				},
			},
			{
				name: "phase-2-provisioning-in-connect-mode",
				want: "infraProvisioning is only read in modes 'provision' and 'adopt'",
				spec: SpokeClusterSpec{
					Mode:              SpokeClusterModeConnect,
					Credential:        CredentialSpec{Type: CredentialTypeKubeconfig, Kubeconfig: kubeconfigArm()},
					InfraProvisioning: &InfraProvisioning{BlueprintRef: &BlueprintReference{Name: "infra"}},
				},
			},
		}

		for _, tc := range cases {
			By(tc.name, func() {
				err := k8sClient.Create(ctx, &SpokeCluster{
					ObjectMeta: metav1.ObjectMeta{Name: tc.name, Namespace: "vela-system"},
					Spec:       tc.spec,
				})
				r.Error(err, "the API server must refuse %s with no webhook running", tc.name)
				r.Contains(err.Error(), tc.want, "the rejection has to name what is wrong")
			})
		}

		By("refusing a name reserved for a credential provider registration", func() {
			err := k8sClient.Create(ctx, &SpokeCluster{
				ObjectMeta: metav1.ObjectMeta{Name: "cluster-credential-provider-aws", Namespace: "vela-system"},
				Spec: SpokeClusterSpec{
					Mode:       SpokeClusterModeConnect,
					Credential: CredentialSpec{Type: CredentialTypeKubeconfig, Kubeconfig: kubeconfigArm()},
				},
			})
			r.Error(err, "the API server must refuse a SpokeCluster named after a provider registration")
			r.Contains(err.Error(), "reserved for credential provider registrations")
		})

		By("bounding configFrom", func() {
			tooMany := make([]ConfigSource, 17)
			for i := range tooMany {
				tooMany[i] = ConfigSource{ConfigMapRef: &ConfigKeyRef{Name: fmt.Sprintf("cm-%d", i)}}
			}
			long := strings.Repeat("a", 254)
			for name, sources := range map[string][]ConfigSource{
				"too-many-sources": tooMany,
				"long-ref-name":    {{ConfigMapRef: &ConfigKeyRef{Name: long}}},
				"long-ref-key":     {{SecretRef: &ConfigKeyRef{Name: "team", Key: long}}},
			} {
				err := k8sClient.Create(ctx, &SpokeCluster{
					ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "vela-system"},
					Spec: SpokeClusterSpec{
						Mode: SpokeClusterModeConnect,
						Credential: CredentialSpec{Type: CredentialTypeCredentialProvider, CredentialProvider: &CredentialProviderCredential{
							Name: "aws", ConfigFrom: sources,
						}},
					},
				})
				r.Error(err, "the API server must refuse %s", name)
				r.Contains(err.Error(), "spec.credential.credentialProvider.configFrom", name)
			}
		})

		By("admitting a provider spoke with a custom name and a config the CRD knows nothing about", func() {
			r.NoError(k8sClient.Create(ctx, &SpokeCluster{
				ObjectMeta: metav1.ObjectMeta{Name: "custom-provider", Namespace: "vela-system"},
				Spec: SpokeClusterSpec{
					Mode:       SpokeClusterModeConnect,
					Credential: CredentialSpec{Type: CredentialTypeCredentialProvider, CredentialProvider: providerArm("my-cloud-2")},
				},
			}))
		})

		By("admitting a provider spoke with only configFrom, defaulting the key", func() {
			sc := &SpokeCluster{
				ObjectMeta: metav1.ObjectMeta{Name: "config-from-only", Namespace: "vela-system"},
				Spec: SpokeClusterSpec{
					Mode: SpokeClusterModeConnect,
					Credential: CredentialSpec{Type: CredentialTypeCredentialProvider, CredentialProvider: &CredentialProviderCredential{
						Name:       "aws",
						ConfigFrom: []ConfigSource{{ConfigMapRef: &ConfigKeyRef{Name: "shared"}}, {SecretRef: &ConfigKeyRef{Name: "team", Key: "aws"}}},
					}},
				},
			}
			r.NoError(k8sClient.Create(ctx, sc))
			sources := sc.Spec.Credential.CredentialProvider.ConfigFrom
			r.Equal("config", sources[0].ConfigMapRef.Key)
			r.Equal("aws", sources[1].SecretRef.Key)
		})

		By("still admitting the Phase 2 stubs that are deliberately accepted", func() {
			// blueprintRef and rolloutStrategyRef are inert in Phase 1 but accepted, so
			// GitOps can land the Phase 2 shape early. Only infraProvisioning is refused.
			r.NoError(k8sClient.Create(ctx, &SpokeCluster{
				ObjectMeta: metav1.ObjectMeta{Name: "accepted-stubs", Namespace: "vela-system"},
				Spec: SpokeClusterSpec{
					Mode:               SpokeClusterModeConnect,
					Credential:         CredentialSpec{Type: CredentialTypeKubeconfig, Kubeconfig: kubeconfigArm()},
					BlueprintRef:       &BlueprintReference{Name: "blueprint"},
					RolloutStrategyRef: &BlueprintReference{Name: "rollout"},
				},
			}))
		})

		By("refusing a connect spoke that tries to move straight to provision", func() {
			spoke := &SpokeCluster{
				ObjectMeta: metav1.ObjectMeta{Name: "connect-to-provision", Namespace: "vela-system"},
				Spec: SpokeClusterSpec{
					Mode:       SpokeClusterModeConnect,
					Credential: CredentialSpec{Type: CredentialTypeKubeconfig, Kubeconfig: kubeconfigArm()},
				},
			}
			r.NoError(k8sClient.Create(ctx, spoke))
			spoke.Spec.Mode = SpokeClusterModeProvision
			spoke.Spec.InfraProvisioning = &InfraProvisioning{BlueprintRef: &BlueprintReference{Name: "infra"}}
			err := k8sClient.Update(ctx, spoke)
			r.Error(err, "connect to provision is not an allowed mode transition")
			r.Contains(err.Error(), "release", "the rejection has to spell out the allowed transitions")
		})

		By("letting a connect spoke adopt its cluster", func() {
			spoke := &SpokeCluster{
				ObjectMeta: metav1.ObjectMeta{Name: "connect-to-adopt", Namespace: "vela-system"},
				Spec: SpokeClusterSpec{
					Mode:       SpokeClusterModeConnect,
					Credential: CredentialSpec{Type: CredentialTypeKubeconfig, Kubeconfig: kubeconfigArm()},
				},
			}
			r.NoError(k8sClient.Create(ctx, spoke))
			spoke.Spec.Mode = SpokeClusterModeAdopt
			spoke.Spec.InfraProvisioning = &InfraProvisioning{BlueprintRef: &BlueprintReference{Name: "infra"}}
			r.NoError(k8sClient.Update(ctx, spoke), "connect to adopt is an allowed mode transition")
		})
	})

	// The stored CRD has to carry the release counter through the status subresource,
	// otherwise the controller's per-incarnation Application name resets on every pass.
	It("StatusRoundTripsInfraIncarnation", func() {
		t := GinkgoT()
		r := require.New(t)
		ctx := context.Background()

		spoke := &SpokeCluster{
			ObjectMeta: metav1.ObjectMeta{Name: "incarnation-counter", Namespace: "vela-system"},
			Spec: SpokeClusterSpec{
				Mode: SpokeClusterModeConnect,
				Credential: CredentialSpec{
					Type:       CredentialTypeKubeconfig,
					Kubeconfig: &KubeconfigCredential{SecretRef: SecretKeyRef{Name: "some-kubeconfig"}},
				},
			},
		}
		r.NoError(k8sClient.Create(ctx, spoke))
		spoke.Status.InfraIncarnation = 3
		r.NoError(k8sClient.Status().Update(ctx, spoke))

		got := &SpokeCluster{}
		r.NoError(k8sClient.Get(ctx, client.ObjectKeyFromObject(spoke), got))
		r.Equal(int32(3), got.Status.InfraIncarnation, "status.infraIncarnation must round-trip through the API server")
	})

	// spec.bootstrap names the ClusterPlane the hub renders into the spoke's runtime
	// install. It is valid in every mode, so a connect spoke carries it unchanged.
	It("AcceptsBootstrapPlaneRefInConnectMode", func() {
		r := require.New(GinkgoT())
		ctx := context.Background()

		r.NoError(k8sClient.Create(ctx, &SpokeCluster{
			ObjectMeta: metav1.ObjectMeta{Name: "bootstrap-connect", Namespace: "vela-system"},
			Spec: SpokeClusterSpec{
				Mode: SpokeClusterModeConnect,
				Credential: CredentialSpec{
					Type:       CredentialTypeKubeconfig,
					Kubeconfig: &KubeconfigCredential{SecretRef: SecretKeyRef{Name: "some-kubeconfig"}},
				},
				Bootstrap: &BootstrapSpec{PlaneRef: PlaneReference{Name: "foundation-runtime"}},
			},
		}), "a connect spoke with spec.bootstrap.planeRef must be admitted")
	})

	// An empty bootstrap block says nothing about which plane to render, so the
	// schema refuses it even with the webhook off.
	It("RejectsBootstrapWithoutPlaneRef", func() {
		r := require.New(GinkgoT())
		ctx := context.Background()

		err := k8sClient.Create(ctx, &SpokeCluster{
			ObjectMeta: metav1.ObjectMeta{Name: "bootstrap-empty", Namespace: "vela-system"},
			Spec: SpokeClusterSpec{
				Mode: SpokeClusterModeConnect,
				Credential: CredentialSpec{
					Type:       CredentialTypeKubeconfig,
					Kubeconfig: &KubeconfigCredential{SecretRef: SecretKeyRef{Name: "some-kubeconfig"}},
				},
				Bootstrap: &BootstrapSpec{},
			},
		})
		r.Error(err, "the API server must refuse spec.bootstrap without a planeRef")
		r.Contains(err.Error(), "planeRef", "the rejection has to name the missing field")
	})

	// status.bootstrap is the kubectl projection of the bootstrap Application and has
	// to survive the status subresource like status.provisioning does.
	It("StatusRoundTripsBootstrap", func() {
		r := require.New(GinkgoT())
		ctx := context.Background()

		spoke := &SpokeCluster{
			ObjectMeta: metav1.ObjectMeta{Name: "bootstrap-status", Namespace: "vela-system"},
			Spec: SpokeClusterSpec{
				Mode: SpokeClusterModeConnect,
				Credential: CredentialSpec{
					Type:       CredentialTypeKubeconfig,
					Kubeconfig: &KubeconfigCredential{SecretRef: SecretKeyRef{Name: "some-kubeconfig"}},
				},
			},
		}
		r.NoError(k8sClient.Create(ctx, spoke))
		want := &ProvisioningStatus{ApplicationName: "sc-x-bootstrap", Healthy: true, Phase: "running", Message: "m"}
		spoke.Status.Bootstrap = want
		r.NoError(k8sClient.Status().Update(ctx, spoke))

		got := &SpokeCluster{}
		r.NoError(k8sClient.Get(ctx, client.ObjectKeyFromObject(spoke), got))
		r.Equal(want, got.Status.Bootstrap, "status.bootstrap must round-trip through the API server")
	})

	// A spoke Cluster names one blueprint revision per lifecycle phase, and the
	// hub reads its status back, so every status field has to survive the
	// subresource unchanged.
	It("ClusterAdmitsAllPhaseRefsAndRoundTripsStatus", func() {
		r := require.New(GinkgoT())
		ctx := context.Background()

		cluster := &Cluster{
			ObjectMeta: metav1.ObjectMeta{Name: "spoke-cluster", Namespace: "vela-system"},
			Spec: ClusterSpec{
				ClusterInit:       &PhaseSpec{BlueprintRef: BlueprintReference{Name: "init-abc12345"}},
				PlaneProvisioning: &PhaseSpec{BlueprintRef: BlueprintReference{Name: "planes-abc12345"}},
				HealthValidation:  &PhaseSpec{BlueprintRef: BlueprintReference{Name: "health-abc12345"}},
			},
		}
		r.NoError(k8sClient.Create(ctx, cluster), "a Cluster with all three phase refs must be admitted")

		now := metav1.NewTime(time.Now().Truncate(time.Second))
		wantStatus := ClusterStatus{
			ObservedGeneration: 1,
			Phase:              ClusterPhaseDegraded,
			Conditions: []metav1.Condition{{
				Type: ClusterConditionBlueprintResolved, Status: metav1.ConditionTrue,
				Reason: "Resolved", Message: "all revisions found", LastTransitionTime: now,
			}},
			Planes: []PlaneStatus{
				{Name: "network", Phase: LifecyclePhaseClusterInit, Application: "network-abc12345", PlaneRevision: "network-abc12345", Healthy: true},
				{Name: "storage", Phase: LifecyclePhasePlaneProvisioning, Application: "storage-abc12345", Healthy: false, Message: "pvc pending"},
			},
			Health: &ClusterHealth{Status: "Degraded", PlanesHealthy: 1, PlanesTotal: 2, LastCheckTime: &now},
		}
		cluster.Status = wantStatus
		r.NoError(k8sClient.Status().Update(ctx, cluster))

		got := &Cluster{}
		r.NoError(k8sClient.Get(ctx, client.ObjectKeyFromObject(cluster), got))
		r.Equal(wantStatus, got.Status, "Cluster status must round-trip through the status subresource")
	})

	// A Cluster that names no phase at all has nothing to run, so the schema
	// refuses it even with no webhook.
	It("ClusterRejectsSpecWithoutAnyPhaseRef", func() {
		r := require.New(GinkgoT())
		ctx := context.Background()

		err := k8sClient.Create(ctx, &Cluster{
			ObjectMeta: metav1.ObjectMeta{Name: "spoke-cluster-empty", Namespace: "vela-system"},
		})
		r.Error(err, "the API server must refuse a Cluster with no phase ref")
		r.Contains(err.Error(), "clusterInit", "the rejection has to name the phases one of which is required")
	})

	// Blueprints written before phases existed carry no phase; they keep working
	// as plain plane provisioning.
	It("BlueprintPlanePhaseDefaultsToPlaneProvisioning", func() {
		r := require.New(GinkgoT())
		ctx := context.Background()

		blueprint := &ClusterBlueprint{
			ObjectMeta: metav1.ObjectMeta{Name: "phase-default", Namespace: "vela-system"},
			Spec: ClusterBlueprintSpec{Planes: []BlueprintPlane{
				{Name: "network", Ref: BlueprintReference{Name: "network"}},
			}},
		}
		r.NoError(k8sClient.Create(ctx, blueprint))
		got := &ClusterBlueprint{}
		r.NoError(k8sClient.Get(ctx, client.ObjectKeyFromObject(blueprint), got))
		r.Equal(LifecyclePhasePlaneProvisioning, got.Spec.Planes[0].Phase, "a plane without a phase is plane provisioning")
	})

	// Anything outside the phase enum is a typo and is refused.
	It("BlueprintPlanePhaseRejectsValueOutsideEnum", func() {
		r := require.New(GinkgoT())
		ctx := context.Background()

		err := k8sClient.Create(ctx, &ClusterBlueprint{
			ObjectMeta: metav1.ObjectMeta{Name: "phase-nonsense", Namespace: "vela-system"},
			Spec: ClusterBlueprintSpec{Planes: []BlueprintPlane{
				{Name: "network", Ref: BlueprintReference{Name: "network"}, Phase: LifecyclePhase("nonsense")},
			}},
		})
		r.Error(err, "the API server must refuse a phase outside the lifecycle enum")
		r.Contains(err.Error(), "phase", "the rejection has to name the field")
	})

	// The revision kinds are what the hub ships to the spoke; each has to store
	// and read back with its labels and pinned references intact.
	It("ClusterPlaneRevisionRoundTrips", func() {
		r := require.New(GinkgoT())
		ctx := context.Background()

		planeRev := &ClusterPlaneRevision{
			ObjectMeta: metav1.ObjectMeta{
				Name: "network-abc12345", Namespace: "vela-system",
				Labels: map[string]string{LabelPlaneName: "network", LabelPlaneHash: "abc12345"},
			},
			Spec: ClusterPlaneRevisionSpec{
				PlaneName: "network", Hash: "abc12345", Description: "cni and dns",
				Components: []ClusterPlaneComponent{{Name: "cilium", Type: "helm"}},
			},
		}
		r.NoError(k8sClient.Create(ctx, planeRev))
		gotPlane := &ClusterPlaneRevision{}
		r.NoError(k8sClient.Get(ctx, client.ObjectKeyFromObject(planeRev), gotPlane))
		r.Equal(planeRev.Spec, gotPlane.Spec)
		r.Equal("network", gotPlane.Labels[LabelPlaneName])
	})

	It("ClusterBlueprintRevisionRoundTrips", func() {
		r := require.New(GinkgoT())
		ctx := context.Background()

		blueprintRev := &ClusterBlueprintRevision{
			ObjectMeta: metav1.ObjectMeta{
				Name: "base-def67890", Namespace: "vela-system",
				Labels: map[string]string{LabelBlueprintName: "base", LabelBlueprintHash: "def67890"},
			},
			Spec: ClusterBlueprintRevisionSpec{
				BlueprintName: "base", Hash: "def67890",
				Planes: []BlueprintPlaneRevision{
					{Name: "network", Phase: LifecyclePhaseClusterInit, PlaneRevision: "network-abc12345"},
					{Name: "storage", Phase: LifecyclePhasePlaneProvisioning, PlaneRevision: "storage-abc12345", DependsOn: []string{"network"}},
				},
			},
		}
		r.NoError(k8sClient.Create(ctx, blueprintRev))
		gotBlueprint := &ClusterBlueprintRevision{}
		r.NoError(k8sClient.Get(ctx, client.ObjectKeyFromObject(blueprintRev), gotBlueprint))
		r.Equal(blueprintRev.Spec, gotBlueprint.Spec)
	})

	// Phase has no omitempty, so a plane left without one serializes as the
	// empty string, which the enum refuses. That is what keeps a snapshot from
	// leaving a plane's stage blank; the field being required never comes into
	// play here.
	It("ClusterBlueprintRevisionRejectsEmptyPlanePhase", func() {
		r := require.New(GinkgoT())
		ctx := context.Background()

		err := k8sClient.Create(ctx, &ClusterBlueprintRevision{
			ObjectMeta: metav1.ObjectMeta{Name: "base-nophase", Namespace: "vela-system"},
			Spec: ClusterBlueprintRevisionSpec{
				BlueprintName: "base", Hash: "nophase0",
				Planes: []BlueprintPlaneRevision{{Name: "network", PlaneRevision: "network-abc12345"}},
			},
		})
		r.Error(err, "the phase enum must refuse the empty string a plane without a phase serializes to")
		r.Contains(err.Error(), "phase")
	})

	// The plane name becomes the spoke Application name, so the snapshot refuses
	// anything that is not a DNS-1123 label even though the source blueprint
	// already checked it.
	It("ClusterBlueprintRevisionRejectsNonDNSPlaneName", func() {
		r := require.New(GinkgoT())
		ctx := context.Background()

		err := k8sClient.Create(ctx, &ClusterBlueprintRevision{
			ObjectMeta: metav1.ObjectMeta{Name: "base-badname", Namespace: "vela-system"},
			Spec: ClusterBlueprintRevisionSpec{
				BlueprintName: "base", Hash: "badname0",
				Planes: []BlueprintPlaneRevision{{Name: "Net_Work", Phase: LifecyclePhaseClusterInit, PlaneRevision: "network-abc12345"}},
			},
		})
		r.Error(err, "the API server must refuse a plane name that is not a DNS-1123 label")
		r.Contains(err.Error(), "name")
	})
})
