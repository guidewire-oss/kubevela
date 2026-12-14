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

package controllers_test

import (
	"context"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	configv1alpha1 "github.com/oam-dev/kubevela/apis/config.oam.dev/v1alpha1"
	"github.com/oam-dev/kubevela/apis/core.oam.dev/v1beta1"
	veltypes "github.com/oam-dev/kubevela/apis/types"
)

const (
	cloudStorageCrateName    = "cloud-storage"
	cloudStorageVersion      = "1.0.0"
	cloudStorageRegistryName = "cluster-info-oci"
	cloudStorageRelPath      = "docs/examples/crate-cluster-info/cloud-storage"
)

// A crate whose lines read context.clusterInfo installs the line for the
// hub's provider, and switches lines when the cluster-info Config changes.
var _ = Describe("Crate lines decided by the cluster's facts", Ordered, func() {
	var (
		ctx      context.Context
		repoRoot string
	)
	key := k8stypes.NamespacedName{Name: "cluster-info", Namespace: veltypes.DefaultKubeVelaNS}
	definition := func(line string) k8stypes.NamespacedName {
		return k8stypes.NamespacedName{Name: cloudStorageCrateName + "-" + line + "-bucket", Namespace: veltypes.DefaultKubeVelaNS}
	}
	setProvider := func(provider string) {
		raw := []byte(`{"clusterName":"e2e","provider":"` + provider + `","region":"us-east-1"}`)
		var cfg configv1alpha1.Config
		err := k8sClient.Get(ctx, key, &cfg)
		if k8serrors.IsNotFound(err) {
			cfg = configv1alpha1.Config{
				ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace},
				Spec: configv1alpha1.ConfigSpec{
					TemplateRef: &configv1alpha1.ConfigTemplateReference{Name: "cluster-info"},
					Properties:  &runtime.RawExtension{Raw: raw},
				},
			}
			Expect(k8sClient.Create(ctx, &cfg)).Should(Succeed())
			return
		}
		Expect(err).ShouldNot(HaveOccurred())
		cfg.Spec.Properties = &runtime.RawExtension{Raw: raw}
		Expect(k8sClient.Update(ctx, &cfg)).Should(Succeed())
	}

	BeforeAll(func() {
		ctx = context.Background()
		repoRoot = cratePublishRepoRoot()

		By("bringing up an OCI registry and publishing the example crate")
		registryNS := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: randomNamespaceName("cluster-info-registry")}}
		Expect(k8sClient.Create(ctx, registryNS)).Should(Succeed())
		DeferCleanup(func() {
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, registryNS, client.PropagationPolicy(metav1.DeletePropagationForeground)))).Should(Succeed())
		})
		Expect(createOCIRegistry(ctx, k8sClient, registryNS.Name)).Should(Succeed())
		waitForOCIRegistryDeploymentAvailable(ctx, registryNS.Name)
		registryURL := crateE2ERegistryURL(ctx, registryNS.Name)
		registryBase, err := registryHTTPBase(registryURL)
		Expect(err).ShouldNot(HaveOccurred())
		waitForOCIRegistryReachable(registryBase + "/v2/")
		runVelaCommandSucceed(repoRoot, "crate", "registry", "add", cloudStorageRegistryName, registryURL, "--type", "oci")
		runVelaCommandSucceed(repoRoot, "crate", "publish", cloudStorageRelPath, "--registry", cloudStorageRegistryName)

		By("describing the hub as an AWS cluster")
		setProvider("aws")
	})

	AfterAll(func() {
		_ = k8sClient.Delete(ctx, &v1beta1.Application{ObjectMeta: metav1.ObjectMeta{Name: "crate-" + cloudStorageCrateName + "-deploy", Namespace: veltypes.DefaultKubeVelaNS}})
		_ = k8sClient.Delete(ctx, &configv1alpha1.Config{ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace}})
		_, _ = runVelaCommand(repoRoot, "crate", "registry", "delete", cloudStorageRegistryName)
		Eventually(func(g Gomega) {
			err := k8sClient.Get(ctx, k8stypes.NamespacedName{Name: "crate-" + cloudStorageCrateName, Namespace: veltypes.DefaultKubeVelaNS}, &v1beta1.Application{})
			g.Expect(k8serrors.IsNotFound(err)).Should(BeTrue())
		}, 90*time.Second, 3*time.Second).Should(Succeed())
	})

	It("installs the line for the hub's provider", func() {
		runVelaCommandSucceed(repoRoot, "crate", "deploy", cloudStorageCrateName, "--registry", cloudStorageRegistryName, "--version", cloudStorageVersion)
		Eventually(func(g Gomega) {
			g.Expect(k8sClient.Get(ctx, definition("v1"), &v1beta1.ComponentDefinition{})).Should(Succeed())
		}, 90*time.Second, 3*time.Second).Should(Succeed())
		err := k8sClient.Get(ctx, definition("v2"), &v1beta1.ComponentDefinition{})
		Expect(k8serrors.IsNotFound(err)).Should(BeTrue(), "the gcp line does not install on an aws hub")
	})

	It("switches lines when the cluster's facts change", func() {
		setProvider("gcp")
		Eventually(func(g Gomega) {
			g.Expect(k8sClient.Get(ctx, definition("v2"), &v1beta1.ComponentDefinition{})).Should(Succeed())
			err := k8sClient.Get(ctx, definition("v1"), &v1beta1.ComponentDefinition{})
			g.Expect(k8serrors.IsNotFound(err)).Should(BeTrue(), "the aws line no Application uses goes")
		}, 120*time.Second, 3*time.Second).Should(Succeed())
	})
})
