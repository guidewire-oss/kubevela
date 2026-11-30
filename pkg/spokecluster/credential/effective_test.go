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
	"context"

	. "github.com/onsi/ginkgo/v2"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/oam-dev/kubevela/apis/core.oam.dev/v1beta1"
)

func genericCredential(name, config string) v1beta1.CredentialSpec {
	return v1beta1.CredentialSpec{
		Type:     v1beta1.CredentialTypeProvider,
		Provider: &v1beta1.ProviderCredential{Name: name, Config: runtime.RawExtension{Raw: []byte(config)}},
	}
}

func typedKubeconfigCredential(ref v1beta1.SecretKeyRef) v1beta1.CredentialSpec {
	return v1beta1.CredentialSpec{
		Type:       v1beta1.CredentialTypeKubeconfig,
		Kubeconfig: &v1beta1.KubeconfigCredential{SecretRef: ref},
	}
}

func typedAWSCredential() v1beta1.CredentialSpec {
	return v1beta1.CredentialSpec{
		Type: v1beta1.CredentialTypeAWS,
		AWS: &v1beta1.AWSCredential{
			AuthMode: v1beta1.AWSAuthModeIRSA, ClusterName: "spoke-b", Region: "us-west-2",
			RoleARN: "arn:aws:iam::222222222222:role/vela-spoke-b", ExternalID: "ext",
		},
	}
}

// The four spellings: each credential that works has a typed arm and a generic form,
// and the two must resolve to the same thing.
var _ = It("EffectiveCredentialFourSpellings", func() {
	t := GinkgoT()
	ref := v1beta1.SecretKeyRef{Name: "spoke-a-kubeconfig", Namespace: "vela-system", Key: "config"}

	typedKC, err := EffectiveCredential(typedKubeconfigCredential(ref))
	require.NoError(t, err)
	genericKC, err := EffectiveCredential(genericCredential("kubeconfig",
		`{"secretRef":{"name":"spoke-a-kubeconfig","namespace":"vela-system","key":"config"}}`))
	require.NoError(t, err)
	for name, eff := range map[string]*Effective{"typed kubeconfig": typedKC, "generic kubeconfig": genericKC} {
		By(name, func() {
			require.True(t, eff.IsBuiltinKubeconfig())
			require.Equal(t, ProviderNameKubeconfig, eff.Provider)
			require.Nil(t, eff.Ref, "the built-in kubeconfig provider is never sent to cluster-gateway")
			require.Equal(t, ref, eff.Kubeconfig.SecretRef)
		})
	}
	require.Equal(t, typedKC, genericKC)

	typedAWS, err := EffectiveCredential(typedAWSCredential())
	require.NoError(t, err)
	genericAWS, err := EffectiveCredential(genericCredential("aws",
		`{"region":"us-west-2","clusterName":"spoke-b","externalId":"ext","roleArn":"arn:aws:iam::222222222222:role/vela-spoke-b"}`))
	require.NoError(t, err)
	for name, eff := range map[string]*Effective{"typed aws": typedAWS, "generic aws": genericAWS} {
		By(name, func() {
			require.False(t, eff.IsBuiltinKubeconfig())
			require.Nil(t, eff.Kubeconfig)
			require.Equal(t, ProviderNameAWS, eff.Provider)
			require.Equal(t, ProviderNameAWS, eff.Ref.Name)
		})
	}
	require.Equal(t, typedAWS, genericAWS)

	custom, err := EffectiveCredential(genericCredential("test", `{"endpoint":"https://10.0.0.5:6443"}`))
	require.NoError(t, err)
	require.Equal(t, "test", custom.Provider)
	require.Equal(t, `{"endpoint":"https://10.0.0.5:6443"}`, string(custom.Ref.Config))
})

var _ = It("EffectiveCredentialGenericKubeconfigDefaults", func() {
	t := GinkgoT()
	// Only a name: namespace and key stay empty here and are defaulted where the Secret
	// is read, exactly as for the typed arm.
	eff, err := EffectiveCredential(genericCredential("kubeconfig", `{"secretRef":{"name":"spoke-a-kubeconfig"}}`))
	require.NoError(t, err)
	require.Equal(t, v1beta1.SecretKeyRef{Name: "spoke-a-kubeconfig"}, eff.Kubeconfig.SecretRef)
})

var _ = It("EffectiveCredentialIsAView", func() {
	t := GinkgoT()
	cred := typedKubeconfigCredential(v1beta1.SecretKeyRef{Name: "spoke-a-kubeconfig"})
	eff, err := EffectiveCredential(cred)
	require.NoError(t, err)
	eff.Kubeconfig.SecretRef.Key = "changed"
	require.Empty(t, cred.Kubeconfig.SecretRef.Key, "the effective form must not alias the stored object")
})

var _ = It("EffectiveCredentialUnhandledTypes", func() {
	t := GinkgoT()
	for _, ct := range []v1beta1.CredentialType{v1beta1.CredentialTypeAzure, v1beta1.CredentialTypeGCP, "oracle"} {
		eff, err := EffectiveCredential(v1beta1.CredentialSpec{Type: ct})
		require.NoError(t, err)
		require.Nil(t, eff)
		require.False(t, eff.IsBuiltinKubeconfig(), "IsBuiltinKubeconfig must be nil-safe")
	}
})

var _ = It("EffectiveCredentialRejectsBadInput", func() {
	t := GinkgoT()
	cases := map[string]struct {
		cred    v1beta1.CredentialSpec
		wantErr string
	}{
		"typed kubeconfig without its arm": {v1beta1.CredentialSpec{Type: v1beta1.CredentialTypeKubeconfig}, "credential.kubeconfig is required"},
		"typed aws without its arm":        {v1beta1.CredentialSpec{Type: v1beta1.CredentialTypeAWS}, "credential.aws is required"},
		"provider without its arm":         {v1beta1.CredentialSpec{Type: v1beta1.CredentialTypeProvider}, "credential.provider is required"},
		"provider without a name":          {genericCredential("", `{}`), "name is required"},
		"kubeconfig without a config":      {genericCredential("kubeconfig", ``), "got nothing"},
		"kubeconfig with a null config":    {genericCredential("kubeconfig", `null`), "got null"},
		"kubeconfig without secretRef":     {genericCredential("kubeconfig", `{}`), "secretRef is required"},
		"kubeconfig with an unknown key":   {genericCredential("kubeconfig", `{"secretRef":{"name":"a"},"context":"prod"}`), `unknown field "context"`},
		"kubeconfig with a misspelt key":   {genericCredential("kubeconfig", `{"secretRef":{"name":"a","ns":"b"}}`), `unknown field "ns"`},
		"kubeconfig with a wrong type":     {genericCredential("kubeconfig", `{"secretRef":"a"}`), "takes only secretRef"},
	}
	for name, tc := range cases {
		By(name, func() {
			eff, err := EffectiveCredential(tc.cred)
			require.Error(t, err)
			require.Nil(t, eff)
			require.Contains(t, err.Error(), tc.wantErr)
		})
	}
})

var _ = It("ProviderRefForIgnoresBuiltinKubeconfig", func() {
	t := GinkgoT()
	// Even a config that would not parse: the name alone decides that this is not a
	// cluster-gateway provider.
	for _, config := range []string{`{"secretRef":{"name":"a"}}`, `{"anything":1}`} {
		ref, err := ProviderRefFor(genericCredential("kubeconfig", config))
		require.NoError(t, err)
		require.Nil(t, ref)
	}
})

var _ = It("EffectiveProviderName", func() {
	t := GinkgoT()
	require.Equal(t, "kubeconfig", EffectiveProviderName(typedKubeconfigCredential(v1beta1.SecretKeyRef{Name: "a"})))
	require.Equal(t, "kubeconfig", EffectiveProviderName(genericCredential("kubeconfig", `{}`)))
	require.Equal(t, "aws", EffectiveProviderName(typedAWSCredential()))
	require.Equal(t, "aws", EffectiveProviderName(genericCredential("aws", `{}`)))
	require.Equal(t, "test", EffectiveProviderName(genericCredential("test", `{}`)))
	require.Equal(t, "provider", EffectiveProviderName(v1beta1.CredentialSpec{Type: v1beta1.CredentialTypeProvider}))
})

// The generic form goes through the same Materialize as the typed arm: same Secret
// lookup, same defaults, same rejections.
var _ = It("KubeconfigProviderGenericForm", func() {
	t := GinkgoT()
	spoke := func(config string) *v1beta1.SpokeCluster {
		return &v1beta1.SpokeCluster{
			ObjectMeta: metav1.ObjectMeta{Name: "spoke-a", Namespace: "vela-system"},
			Spec:       v1beta1.SpokeClusterSpec{Credential: genericCredential("kubeconfig", config)},
		}
	}
	cli := newFakeClient(t).WithObjects(
		kubeconfigSecret("vela-system", "token-kc", DefaultKubeconfigSecretKey, tokenKubeconfig),
		kubeconfigSecret("vela-system", "cert-kc", "custom", certKubeconfig),
		kubeconfigSecret("vela-system", "exec-kc", DefaultKubeconfigSecretKey, execKubeconfig),
		kubeconfigSecret("other", "token-kc", DefaultKubeconfigSecretKey, tokenKubeconfig),
	).Build()
	p := NewKubeconfigProvider()

	By("token, default key and namespace", func() {
		m, err := p.Materialize(context.Background(), cli, spoke(`{"secretRef":{"name":"token-kc"}}`))
		require.NoError(t, err)
		require.Equal(t, "https://spoke.example.com:6443", m.Endpoint)
		require.Equal(t, "super-secret-token", m.Token)
		require.False(t, m.HasClientCert())
	})
	By("client cert, explicit key and same namespace", func() {
		m, err := p.Materialize(context.Background(), cli, spoke(`{"secretRef":{"name":"cert-kc","namespace":"vela-system","key":"custom"}}`))
		require.NoError(t, err)
		require.True(t, m.HasClientCert())
		require.Empty(t, m.Token)
	})
	By("cross-namespace secretRef refused", func() {
		_, err := p.Materialize(context.Background(), cli, spoke(`{"secretRef":{"name":"token-kc","namespace":"other"}}`))
		require.Error(t, err)
		require.Contains(t, err.Error(), "cross-namespace kubeconfig secretRef is not permitted")
	})
	By("exec kubeconfig refused with the provider pointer", func() {
		_, err := p.Materialize(context.Background(), cli, spoke(`{"secretRef":{"name":"exec-kc"}}`))
		require.Error(t, err)
		require.Contains(t, err.Error(), `use credential type "provider" with provider "aws" instead`)
	})
	By("unknown config key refused", func() {
		_, err := p.Materialize(context.Background(), cli, spoke(`{"secretRef":{"name":"token-kc"},"extra":1}`))
		require.Error(t, err)
		require.Contains(t, err.Error(), `unknown field "extra"`)
	})
	By("a provider credential that is not kubeconfig is not materialized here", func() {
		sc := spoke(`{}`)
		sc.Spec.Credential = genericCredential("aws", `{"clusterName":"x"}`)
		_, err := p.Materialize(context.Background(), cli, sc)
		require.Error(t, err)
		require.Contains(t, err.Error(), "not a kubeconfig credential")
	})
})
