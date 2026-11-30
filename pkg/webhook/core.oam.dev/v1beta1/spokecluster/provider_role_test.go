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
)

var _ = Describe("checkUniqueProviderRole", func() {
	const role = "arn:aws:iam::222222222222:role/vela-spoke-a"

	providerSpoke := func(namespace, name, provider, config string) *v1beta1.SpokeCluster {
		return &v1beta1.SpokeCluster{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
			Spec: v1beta1.SpokeClusterSpec{Credential: v1beta1.CredentialSpec{
				Type: v1beta1.CredentialTypeProvider,
				Provider: &v1beta1.ProviderCredential{
					Name:   provider,
					Config: runtime.RawExtension{Raw: []byte(config)},
				},
			}},
		}
	}
	typedAWSSpoke := func(namespace, name, roleARN string) *v1beta1.SpokeCluster {
		return &v1beta1.SpokeCluster{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
			Spec: v1beta1.SpokeClusterSpec{Credential: v1beta1.CredentialSpec{
				Type: v1beta1.CredentialTypeAWS,
				AWS: &v1beta1.AWSCredential{
					AuthMode: "podIdentity", ClusterName: name, Region: "us-west-2",
					RoleARN: roleARN, ExternalID: "ext",
				},
			}},
		}
	}
	listOf := func(items ...*v1beta1.SpokeCluster) *v1beta1.SpokeClusterList {
		list := &v1beta1.SpokeClusterList{}
		for _, item := range items {
			list.Items = append(list.Items, *item)
		}
		return list
	}
	awsConfig := func(roleARN string) string {
		return `{"clusterName":"c","region":"us-west-2","externalId":"ext","roleArn":"` + roleARN + `"}`
	}

	It("refuses a provider spoke whose roleArn another provider spoke already uses", func() {
		existing := providerSpoke("team-a", "spoke-a", "aws", awsConfig(role))
		incoming := providerSpoke("team-b", "spoke-b", "aws", awsConfig(role))
		errs := checkUniqueProviderRole(incoming, listOf(existing))
		gomega.Expect(errs).To(gomega.HaveLen(1))
		gomega.Expect(errs[0].Field).To(gomega.Equal("spec.credential.provider.config.roleArn"))
		gomega.Expect(errs[0].Error()).To(gomega.ContainSubstring("team-a/spoke-a"))
	})

	It("refuses across the typed aws arm and the generic form", func() {
		existing := typedAWSSpoke("team-a", "spoke-a", role)
		incoming := providerSpoke("team-b", "spoke-b", "aws", awsConfig(role))
		gomega.Expect(checkUniqueProviderRole(incoming, listOf(existing))).To(gomega.HaveLen(1))

		errs := checkUniqueProviderRole(typedAWSSpoke("team-b", "spoke-b", role),
			listOf(providerSpoke("team-a", "spoke-a", "aws", awsConfig(role))))
		gomega.Expect(errs).To(gomega.HaveLen(1))
		gomega.Expect(errs[0].Field).To(gomega.Equal("spec.credential.aws.roleArn"))
	})

	It("allows an update of the same SpokeCluster", func() {
		spoke := providerSpoke("team-a", "spoke-a", "aws", awsConfig(role))
		gomega.Expect(checkUniqueProviderRole(spoke, listOf(spoke))).To(gomega.BeEmpty())
	})

	It("allows distinct roles, another provider, and a config with no roleArn", func() {
		existing := providerSpoke("team-a", "spoke-a", "aws", awsConfig(role))
		gomega.Expect(checkUniqueProviderRole(
			providerSpoke("team-b", "spoke-b", "aws", awsConfig(role+"-other")), listOf(existing))).To(gomega.BeEmpty())
		gomega.Expect(checkUniqueProviderRole(
			providerSpoke("team-b", "spoke-b", "other-cloud", awsConfig(role)), listOf(existing))).To(gomega.BeEmpty())
		gomega.Expect(checkUniqueProviderRole(
			providerSpoke("team-b", "spoke-b", "test", `{"endpoint":"https://x"}`),
			listOf(providerSpoke("team-a", "spoke-a", "test", `{"endpoint":"https://x"}`)))).To(gomega.BeEmpty())
	})

	It("ignores kubeconfig spokes", func() {
		kubeconfig := &v1beta1.SpokeCluster{
			ObjectMeta: metav1.ObjectMeta{Name: "spoke-k", Namespace: "team-a"},
			Spec: v1beta1.SpokeClusterSpec{Credential: v1beta1.CredentialSpec{
				Type:       v1beta1.CredentialTypeKubeconfig,
				Kubeconfig: &v1beta1.KubeconfigCredential{SecretRef: v1beta1.SecretKeyRef{Name: "k"}},
			}},
		}
		gomega.Expect(checkUniqueProviderRole(kubeconfig,
			listOf(providerSpoke("team-a", "spoke-a", "aws", awsConfig(role))))).To(gomega.BeEmpty())
	})

	It("ignores the built-in kubeconfig provider in the generic form", func() {
		// Two spokes may read the same kubeconfig Secret, and a kubeconfig config has no
		// role. A roleArn key smuggled into it is not read as one either.
		kubeconfig := func(namespace, name, config string) *v1beta1.SpokeCluster {
			return providerSpoke(namespace, name, "kubeconfig", config)
		}
		same := `{"secretRef":{"name":"shared-kubeconfig"}}`
		gomega.Expect(checkUniqueProviderRole(
			kubeconfig("team-a", "spoke-b", same), listOf(kubeconfig("team-a", "spoke-a", same)))).To(gomega.BeEmpty())

		withRole := `{"secretRef":{"name":"shared-kubeconfig"},"roleArn":"` + role + `"}`
		gomega.Expect(checkUniqueProviderRole(
			kubeconfig("team-a", "spoke-b", withRole),
			listOf(providerSpoke("team-a", "spoke-a", "aws", awsConfig(role))))).To(gomega.BeEmpty())
	})
})
