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
	. "github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/oam-dev/kubevela/apis/core.oam.dev/v1beta1"
	"github.com/oam-dev/kubevela/pkg/multicluster"
)

// validKubeconfigSpoke returns a minimal, fully valid SpokeCluster using the
// kubeconfig credential arm.
func validKubeconfigSpoke() *v1beta1.SpokeCluster {
	return &v1beta1.SpokeCluster{
		ObjectMeta: metav1.ObjectMeta{Name: "prod-us-east-1", Namespace: "vela-system"},
		Spec: v1beta1.SpokeClusterSpec{
			Mode: v1beta1.SpokeClusterModeConnect,
			Credential: v1beta1.CredentialSpec{
				Type: v1beta1.CredentialTypeKubeconfig,
				Kubeconfig: &v1beta1.KubeconfigCredential{
					SecretRef: v1beta1.SecretKeyRef{Name: "prod-us-east-1-kubeconfig"},
				},
			},
		},
	}
}

// validProviderSpoke returns a minimal, fully valid credentialProvider SpokeCluster.
func validProviderSpoke() *v1beta1.SpokeCluster {
	return &v1beta1.SpokeCluster{
		ObjectMeta: metav1.ObjectMeta{Name: "spoke-b", Namespace: "vela-system"},
		Spec: v1beta1.SpokeClusterSpec{
			Mode: v1beta1.SpokeClusterModeConnect,
			Credential: v1beta1.CredentialSpec{
				Type: v1beta1.CredentialTypeCredentialProvider,
				CredentialProvider: &v1beta1.CredentialProviderCredential{
					Name: "aws",
					Config: &runtime.RawExtension{Raw: []byte(
						`{"clusterName":"atmos-spoke-b","region":"us-west-2","roleArn":"arn:aws:iam::222222222222:role/vela-spoke-b","externalId":"ext"}`)},
				},
			},
		},
	}
}

var _ = Describe("Validate", func() {
	DescribeTable("accepts valid spokes",
		func(spoke func() *v1beta1.SpokeCluster) {
			errs := Validate(spoke())
			gomega.Expect(errs).To(gomega.BeEmpty())
		},
		Entry("valid kubeconfig spoke", validKubeconfigSpoke),
		Entry("valid provider spoke", validProviderSpoke),
		Entry("provider with a custom name and an empty config object", func() *v1beta1.SpokeCluster {
			sc := validProviderSpoke()
			sc.Spec.Credential.CredentialProvider.Name = "my-cloud-2"
			sc.Spec.Credential.CredentialProvider.Config = &runtime.RawExtension{Raw: []byte(`{}`)}
			return sc
		}),
		Entry("provider with no config and configFrom sources", func() *v1beta1.SpokeCluster {
			sc := validProviderSpoke()
			sc.Spec.Credential.CredentialProvider.Config = nil
			sc.Spec.Credential.CredentialProvider.ConfigFrom = []v1beta1.ConfigSource{
				{ConfigMapRef: &v1beta1.ConfigKeyRef{Name: "shared", Key: "config"}},
				{SecretRef: &v1beta1.ConfigKeyRef{Name: "team", Key: "config"}},
			}
			return sc
		}),
		Entry("kubeconfig with explicit same-namespace secretRef", func() *v1beta1.SpokeCluster {
			sc := validKubeconfigSpoke()
			sc.Spec.Credential.Kubeconfig.SecretRef.Namespace = sc.Namespace
			return sc
		}),
		Entry("blueprintRef and rolloutStrategyRef are accepted and ignored", func() *v1beta1.SpokeCluster {
			sc := validKubeconfigSpoke()
			sc.Spec.BlueprintRef = &v1beta1.BlueprintReference{Name: "baseline-platform", Revision: "v1"}
			sc.Spec.RolloutStrategyRef = &v1beta1.BlueprintReference{Name: "canary-10pct", Revision: "v2"}
			return sc
		}),
		Entry("bootstrap with a planeRef is accepted in connect mode", func() *v1beta1.SpokeCluster {
			sc := validKubeconfigSpoke()
			sc.Spec.Bootstrap = &v1beta1.BootstrapSpec{PlaneRef: v1beta1.PlaneReference{Name: "foundation-runtime"}}
			return sc
		}),
		Entry("bootstrap with a planeRef is accepted in provision mode", func() *v1beta1.SpokeCluster {
			sc := spokeInMode(v1beta1.SpokeClusterModeProvision)
			sc.Spec.Bootstrap = &v1beta1.BootstrapSpec{PlaneRef: v1beta1.PlaneReference{Name: "foundation-runtime"}}
			return sc
		}),
	)

	DescribeTable("rejects invalid spokes",
		func(base func() *v1beta1.SpokeCluster, mutate func(*v1beta1.SpokeCluster), wantField string) {
			sc := base()
			mutate(sc)

			errs := Validate(sc)
			gomega.Expect(errs).NotTo(gomega.BeEmpty(), "expected a validation error")

			var fields []string
			for _, e := range errs {
				fields = append(fields, e.Field)
			}
			gomega.Expect(fields).To(gomega.ContainElement(wantField), "errors: %v", errs.ToAggregate())
		},
		Entry("provision mode without infraProvisioning", validKubeconfigSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Mode = v1beta1.SpokeClusterModeProvision
		}, "spec.infraProvisioning.blueprintRef.name"),
		Entry("provision mode with infraProvisioning but no blueprintRef", validKubeconfigSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Mode = v1beta1.SpokeClusterModeProvision
			sc.Spec.InfraProvisioning = &v1beta1.InfraProvisioning{}
		}, "spec.infraProvisioning.blueprintRef.name"),
		Entry("provision mode with an empty blueprintRef name", validKubeconfigSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Mode = v1beta1.SpokeClusterModeProvision
			sc.Spec.InfraProvisioning = &v1beta1.InfraProvisioning{BlueprintRef: &v1beta1.BlueprintReference{}}
		}, "spec.infraProvisioning.blueprintRef.name"),
		Entry("adopt mode without infraProvisioning", validKubeconfigSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Mode = v1beta1.SpokeClusterModeAdopt
		}, "spec.infraProvisioning.blueprintRef.name"),
		Entry("unknown mode", validKubeconfigSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Mode = "import"
		}, "spec.mode"),
		Entry("reserved name local", validKubeconfigSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Name = multicluster.ClusterLocalName
		}, "metadata.name"),
		Entry("name reserved for a provider registration", validProviderSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Name = "cluster-credential-provider-aws"
		}, "metadata.name"),
		Entry("both credential arms set (kubeconfig type, provider arm also set)", validKubeconfigSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Credential.CredentialProvider = &v1beta1.CredentialProviderCredential{Name: "aws"}
		}, "spec.credential.credentialProvider"),
		Entry("kubeconfig arm missing", validKubeconfigSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Credential.Kubeconfig = nil
		}, "spec.credential.kubeconfig"),
		Entry("kubeconfig without secretRef.name", validKubeconfigSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Credential.Kubeconfig.SecretRef.Name = ""
		}, "spec.credential.kubeconfig.secretRef.name"),
		Entry("cross-namespace secretRef", validKubeconfigSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Credential.Kubeconfig.SecretRef.Namespace = "other-ns"
		}, "spec.credential.kubeconfig.secretRef.namespace"),
		Entry("removed aws type", validProviderSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Credential.Type = "aws"
		}, "spec.credential.type"),
		Entry("unsupported type", validKubeconfigSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Credential = v1beta1.CredentialSpec{Type: "oracle"}
		}, "spec.credential.type"),
		Entry("kubeconfig arm set alongside type credentialProvider", validProviderSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Credential.Kubeconfig = &v1beta1.KubeconfigCredential{
				SecretRef: v1beta1.SecretKeyRef{Name: "prod-us-east-1-kubeconfig"},
			}
		}, "spec.credential.kubeconfig"),
		Entry("provider arm missing", validProviderSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Credential.CredentialProvider = nil
		}, "spec.credential.credentialProvider"),
		Entry("provider without a name", validProviderSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Credential.CredentialProvider.Name = ""
		}, "spec.credential.credentialProvider.name"),
		Entry("provider name that is not a DNS label", validProviderSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Credential.CredentialProvider.Name = "AWS_East"
		}, "spec.credential.credentialProvider.name"),
		Entry("provider name kubeconfig is reserved", validProviderSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Credential.CredentialProvider.Name = "kubeconfig"
			sc.Spec.Credential.CredentialProvider.Config = &runtime.RawExtension{Raw: []byte(`{"secretRef":{"name":"spoke-a-kubeconfig"}}`)}
		}, "spec.credential.credentialProvider.name"),
		Entry("provider config that is not an object", validProviderSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Credential.CredentialProvider.Config = &runtime.RawExtension{Raw: []byte(`["a"]`)}
		}, "spec.credential.credentialProvider.config"),
		Entry("configFrom item with both references", validProviderSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Credential.CredentialProvider.ConfigFrom = []v1beta1.ConfigSource{
				{ConfigMapRef: &v1beta1.ConfigKeyRef{Name: "a"}, SecretRef: &v1beta1.ConfigKeyRef{Name: "b"}},
			}
		}, "spec.credential.credentialProvider.configFrom[0]"),
		Entry("configFrom item with no reference", validProviderSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Credential.CredentialProvider.ConfigFrom = []v1beta1.ConfigSource{{}}
		}, "spec.credential.credentialProvider.configFrom[0]"),
		Entry("configFrom reference without a name", validProviderSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Credential.CredentialProvider.ConfigFrom = []v1beta1.ConfigSource{
				{ConfigMapRef: &v1beta1.ConfigKeyRef{Name: "a"}},
				{SecretRef: &v1beta1.ConfigKeyRef{}},
			}
		}, "spec.credential.credentialProvider.configFrom[1].secretRef.name"),
		Entry("infraProvisioning set", validKubeconfigSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.InfraProvisioning = &v1beta1.InfraProvisioning{
				BlueprintRef: &v1beta1.BlueprintReference{Name: "infra-a"},
			}
		}, "spec.infraProvisioning"),
		Entry("bootstrap without a planeRef name", validKubeconfigSpoke, func(sc *v1beta1.SpokeCluster) {
			sc.Spec.Bootstrap = &v1beta1.BootstrapSpec{}
		}, "spec.bootstrap.planeRef.name"),
	)
})

var _ = Describe("Default", func() {
	It("defaults secretRef.key and leaves schema-defaulted fields to the schema", func() {
		sc := &v1beta1.SpokeCluster{
			Spec: v1beta1.SpokeClusterSpec{
				Credential: v1beta1.CredentialSpec{
					Type: v1beta1.CredentialTypeKubeconfig,
					Kubeconfig: &v1beta1.KubeconfigCredential{
						SecretRef: v1beta1.SecretKeyRef{Name: "prod-us-east-1-kubeconfig"},
					},
				},
			},
		}

		Default(sc)

		// secretRef.key is the only default the CRD schema cannot express.
		gomega.Expect(sc.Spec.Credential.Kubeconfig.SecretRef.Key).To(gomega.Equal("kubeconfig"))

		// mode, probe knobs, and deletionPolicy carry +kubebuilder:default markers,
		// so the webhook leaves them to the apiserver; setting them here would mask
		// an explicit invalid zero value.
		gomega.Expect(sc.Spec.Mode).To(gomega.BeEmpty())
		gomega.Expect(sc.Spec.ProbeIntervalSeconds).To(gomega.BeZero())
		gomega.Expect(sc.Spec.ProbeTimeoutSeconds).To(gomega.BeZero())
		gomega.Expect(sc.Spec.DeletionPolicy).To(gomega.BeEmpty())
	})

	It("does not touch secretRef.namespace", func() {
		sc := &v1beta1.SpokeCluster{
			Spec: v1beta1.SpokeClusterSpec{
				Credential: v1beta1.CredentialSpec{
					Type: v1beta1.CredentialTypeKubeconfig,
					Kubeconfig: &v1beta1.KubeconfigCredential{
						SecretRef: v1beta1.SecretKeyRef{Name: "prod-us-east-1-kubeconfig"},
					},
				},
			},
		}

		Default(sc)

		gomega.Expect(sc.Spec.Credential.Kubeconfig.SecretRef.Namespace).To(gomega.BeEmpty())
	})

	It("does not overwrite explicit values", func() {
		sc := &v1beta1.SpokeCluster{
			Spec: v1beta1.SpokeClusterSpec{
				Mode:                 v1beta1.SpokeClusterModeConnect,
				ProbeIntervalSeconds: 60,
				ProbeTimeoutSeconds:  20,
				DeletionPolicy:       v1beta1.SpokeDeletionPolicyOrphan,
				Credential: v1beta1.CredentialSpec{
					Type:               v1beta1.CredentialTypeCredentialProvider,
					CredentialProvider: &v1beta1.CredentialProviderCredential{Name: "aws"},
				},
			},
		}

		Default(sc)

		gomega.Expect(sc.Spec.ProbeIntervalSeconds).To(gomega.Equal(int32(60)))
		gomega.Expect(sc.Spec.ProbeTimeoutSeconds).To(gomega.Equal(int32(20)))
		gomega.Expect(sc.Spec.DeletionPolicy).To(gomega.Equal(v1beta1.SpokeDeletionPolicyOrphan))
	})

	It("does not set secretRef.key when secretRef has no name", func() {
		sc := &v1beta1.SpokeCluster{
			Spec: v1beta1.SpokeClusterSpec{
				Credential: v1beta1.CredentialSpec{
					Type:       v1beta1.CredentialTypeKubeconfig,
					Kubeconfig: &v1beta1.KubeconfigCredential{},
				},
			},
		}

		Default(sc)

		gomega.Expect(sc.Spec.Credential.Kubeconfig.SecretRef.Key).To(gomega.BeEmpty())
	})

	It("does not set secretRef.key when kubeconfig arm is unset", func() {
		sc := &v1beta1.SpokeCluster{
			Spec: v1beta1.SpokeClusterSpec{
				Credential: v1beta1.CredentialSpec{
					Type:               v1beta1.CredentialTypeCredentialProvider,
					CredentialProvider: &v1beta1.CredentialProviderCredential{Name: "aws"},
				},
			},
		}

		gomega.Expect(func() { Default(sc) }).NotTo(gomega.Panic())
	})
})

var _ = It("accepts provision mode with a blueprintRef", func() {
	sc := validProviderSpoke()
	sc.Spec.Mode = v1beta1.SpokeClusterModeProvision
	sc.Spec.InfraProvisioning = &v1beta1.InfraProvisioning{BlueprintRef: &v1beta1.BlueprintReference{Name: "eks-capi"}}
	gomega.Expect(Validate(sc)).To(gomega.BeEmpty())
})

var _ = It("accepts adopt mode with a blueprintRef", func() {
	sc := validProviderSpoke()
	sc.Spec.Mode = v1beta1.SpokeClusterModeAdopt
	sc.Spec.InfraProvisioning = &v1beta1.InfraProvisioning{BlueprintRef: &v1beta1.BlueprintReference{Name: "eks-capi"}}
	gomega.Expect(Validate(sc)).To(gomega.BeEmpty())
})

// spokeInMode returns a valid AWS spoke in the given mode. Modes other than
// connect carry the blueprintRef they require, so each fixture would pass
// Validate on its own and the transition tests exercise only the mode rule.
func spokeInMode(mode v1beta1.SpokeClusterMode) *v1beta1.SpokeCluster {
	sc := validProviderSpoke()
	sc.Spec.Mode = mode
	if mode != v1beta1.SpokeClusterModeConnect {
		sc.Spec.InfraProvisioning = &v1beta1.InfraProvisioning{BlueprintRef: &v1beta1.BlueprintReference{Name: "eks-capi"}}
	}
	return sc
}

var _ = Describe("ValidateTransition", func() {
	DescribeTable("enforces the mode state machine",
		func(from, to v1beta1.SpokeClusterMode, allowed bool) {
			errs := ValidateTransition(spokeInMode(from), spokeInMode(to))
			if allowed {
				gomega.Expect(errs).To(gomega.BeEmpty(), "errors: %v", errs.ToAggregate())
				return
			}
			gomega.Expect(errs).To(gomega.HaveLen(1), "errors: %v", errs.ToAggregate())
			gomega.Expect(errs[0].Field).To(gomega.Equal("spec.mode"))
		},
		Entry("connect to adopt", v1beta1.SpokeClusterModeConnect, v1beta1.SpokeClusterModeAdopt, true),
		Entry("provision to adopt", v1beta1.SpokeClusterModeProvision, v1beta1.SpokeClusterModeAdopt, true),
		Entry("provision to connect (release)", v1beta1.SpokeClusterModeProvision, v1beta1.SpokeClusterModeConnect, true),
		Entry("adopt to connect (release)", v1beta1.SpokeClusterModeAdopt, v1beta1.SpokeClusterModeConnect, true),
		Entry("connect to provision", v1beta1.SpokeClusterModeConnect, v1beta1.SpokeClusterModeProvision, false),
		Entry("adopt to provision", v1beta1.SpokeClusterModeAdopt, v1beta1.SpokeClusterModeProvision, false),
		Entry("connect to connect", v1beta1.SpokeClusterModeConnect, v1beta1.SpokeClusterModeConnect, true),
		Entry("provision to provision", v1beta1.SpokeClusterModeProvision, v1beta1.SpokeClusterModeProvision, true),
	)

	It("accepts any mode when there is no old object", func() {
		gomega.Expect(ValidateTransition(nil, spokeInMode(v1beta1.SpokeClusterModeProvision))).To(gomega.BeNil())
	})
})
