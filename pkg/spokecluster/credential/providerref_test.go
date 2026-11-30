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

package credential

import (
	. "github.com/onsi/ginkgo/v2"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/oam-dev/kubevela/apis/core.oam.dev/v1beta1"
)

var _ = It("ProviderRefForProviderArm", func() {
	t := GinkgoT()
	ref, err := ProviderRefFor(v1beta1.CredentialSpec{
		Type: v1beta1.CredentialTypeProvider,
		Provider: &v1beta1.ProviderCredential{
			Name: "test",
			// Unsorted, spaced, with a number and a character json escapes by default.
			Config: runtime.RawExtension{Raw: []byte(`{ "z": 1, "a": {"n": 10000000000000001, "b": "x&y"} }`)},
		},
	})
	require.NoError(t, err)
	require.Equal(t, "test", ref.Name)
	require.Equal(t, `{"a":{"b":"x&y","n":10000000000000001},"z":1}`, string(ref.Config))
})

var _ = It("ProviderRefForTypedAWSArm", func() {
	t := GinkgoT()
	cred := v1beta1.CredentialSpec{
		Type: v1beta1.CredentialTypeAWS,
		AWS: &v1beta1.AWSCredential{
			AuthMode:    v1beta1.AWSAuthModePodIdentity,
			ClusterName: "spoke-b",
			Region:      "us-west-2",
			RoleARN:     "arn:aws:iam::222222222222:role/vela-spoke-b",
			ExternalID:  "ext",
		},
	}
	ref, err := ProviderRefFor(cred)
	require.NoError(t, err)
	require.Equal(t, ProviderNameAWS, ref.Name)
	// authMode is not part of the provider config.
	require.Equal(t,
		`{"clusterName":"spoke-b","externalId":"ext","region":"us-west-2","roleArn":"arn:aws:iam::222222222222:role/vela-spoke-b"}`,
		string(ref.Config))

	// The equivalent generic spoke writes the same bytes.
	generic, err := ProviderRefFor(v1beta1.CredentialSpec{
		Type: v1beta1.CredentialTypeProvider,
		Provider: &v1beta1.ProviderCredential{
			Name:   "aws",
			Config: runtime.RawExtension{Raw: []byte(`{"roleArn":"arn:aws:iam::222222222222:role/vela-spoke-b","region":"us-west-2","externalId":"ext","clusterName":"spoke-b"}`)},
		},
	})
	require.NoError(t, err)
	require.Equal(t, string(ref.Config), string(generic.Config))
})

var _ = It("ProviderRefForOtherTypes", func() {
	t := GinkgoT()
	for _, ct := range []v1beta1.CredentialType{
		v1beta1.CredentialTypeKubeconfig,
		v1beta1.CredentialTypeAzure,
		v1beta1.CredentialTypeGCP,
	} {
		ref, err := ProviderRefFor(v1beta1.CredentialSpec{Type: ct})
		require.NoError(t, err)
		require.Nil(t, ref, "type %q is not resolved by a provider", ct)
	}
})

var _ = It("ProviderRefForRejectsBadInput", func() {
	t := GinkgoT()
	cases := map[string]v1beta1.CredentialSpec{
		"missing provider arm": {Type: v1beta1.CredentialTypeProvider},
		"missing aws arm":      {Type: v1beta1.CredentialTypeAWS},
		"empty name": {Type: v1beta1.CredentialTypeProvider,
			Provider: &v1beta1.ProviderCredential{Config: runtime.RawExtension{Raw: []byte(`{}`)}}},
		"no config": {Type: v1beta1.CredentialTypeProvider,
			Provider: &v1beta1.ProviderCredential{Name: "aws"}},
		"config is null": {Type: v1beta1.CredentialTypeProvider,
			Provider: &v1beta1.ProviderCredential{Name: "aws", Config: runtime.RawExtension{Raw: []byte(`null`)}}},
		"config is a list": {Type: v1beta1.CredentialTypeProvider,
			Provider: &v1beta1.ProviderCredential{Name: "aws", Config: runtime.RawExtension{Raw: []byte(`[1]`)}}},
		"config is a string": {Type: v1beta1.CredentialTypeProvider,
			Provider: &v1beta1.ProviderCredential{Name: "aws", Config: runtime.RawExtension{Raw: []byte(`"x"`)}}},
	}
	for name, cred := range cases {
		By(name, func() {
			ref, err := ProviderRefFor(cred)
			require.Error(t, err)
			require.Nil(t, ref)
		})
	}
})
