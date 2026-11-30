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
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/oam-dev/kubevela/apis/core.oam.dev/v1beta1"
)

// ProviderNameKubeconfig is the one provider name that is built in. It names no
// pod and has no registration: vela-cluster-core reads the kubeconfig itself
// and writes a static gateway Secret. The name is reserved, so a provider
// registered under it with cluster-gateway is never used.
const ProviderNameKubeconfig = "kubeconfig"

// Effective is what a SpokeCluster credential means, whichever way it is
// spelled. There are two spellings of each credential that works today:
//
//	type: provider, provider.name: kubeconfig   ==   type: kubeconfig
//	type: provider, provider.name: aws          ==   type: aws
//
// The generic spelling is the primary one; the typed arms are aliases. Every
// reader of spec.credential goes through EffectiveCredential rather than the
// typed fields, so both spellings behave the same. It is a view: the stored
// object is never rewritten into the other spelling.
//
// Exactly one of Kubeconfig and Ref is set.
type Effective struct {
	// Provider is the provider name: "kubeconfig", "aws", or whatever a
	// generic spoke names.
	Provider string
	// Kubeconfig is set for the built-in kubeconfig provider. It is the
	// source Secret reference, as written: an empty namespace or key is
	// defaulted where it is read, not here.
	Kubeconfig *v1beta1.KubeconfigCredential
	// Ref is set for a provider that cluster-gateway calls.
	Ref *ProviderRef
}

// IsBuiltinKubeconfig reports whether the credential is resolved in this
// process from a kubeconfig Secret. It is nil-safe.
func (e *Effective) IsBuiltinKubeconfig() bool {
	return e != nil && e.Kubeconfig != nil
}

// kubeconfigProviderConfig is the config of the built-in kubeconfig provider:
// the same secretRef the typed kubeconfig arm takes.
type kubeconfigProviderConfig struct {
	SecretRef *v1beta1.SecretKeyRef `json:"secretRef"`
}

// EffectiveCredential resolves a credential to what it means. It returns nil,
// with no error, for a type that neither spelling covers (the typed azure and
// gcp arms, which admission rejects, and anything outside the enum).
//
// An error means the credential is one of the known spellings but cannot be
// read: a missing arm, an empty provider name, or a config that does not
// parse. For provider "kubeconfig" that includes a config with a key other
// than secretRef, or a secretRef with a key other than name, namespace and
// key. Whether the values are acceptable (a name is present, the namespace is
// the SpokeCluster's own) is admission's job, not this function's.
func EffectiveCredential(cred v1beta1.CredentialSpec) (*Effective, error) {
	switch cred.Type {
	case v1beta1.CredentialTypeKubeconfig:
		if cred.Kubeconfig == nil {
			return nil, fmt.Errorf("credential.kubeconfig is required when type is kubeconfig")
		}
		return &Effective{Provider: ProviderNameKubeconfig, Kubeconfig: cred.Kubeconfig.DeepCopy()}, nil
	case v1beta1.CredentialTypeProvider:
		if cred.Provider == nil {
			return nil, fmt.Errorf("credential.provider is required when type is provider")
		}
		if cred.Provider.Name == ProviderNameKubeconfig {
			kc, err := parseKubeconfigProviderConfig(cred.Provider.Config.Raw)
			if err != nil {
				return nil, fmt.Errorf("credential.provider.config: %w", err)
			}
			return &Effective{Provider: ProviderNameKubeconfig, Kubeconfig: kc}, nil
		}
	}
	ref, err := ProviderRefFor(cred)
	if err != nil || ref == nil {
		return nil, err
	}
	return &Effective{Provider: ref.Name, Ref: ref}, nil
}

// EffectiveProviderName is the provider name a credential resolves to, for
// display and metric labels: "kubeconfig" and "aws" for either spelling of
// those, the given name for any other generic spoke. A credential that does
// not resolve falls back to its type, so a broken object still shows something.
func EffectiveProviderName(cred v1beta1.CredentialSpec) string {
	if cred.Type == v1beta1.CredentialTypeProvider && cred.Provider != nil && cred.Provider.Name != "" {
		return cred.Provider.Name
	}
	return string(cred.Type)
}

// parseKubeconfigProviderConfig reads the config of provider "kubeconfig".
// Unknown keys are an error rather than ignored: a misspelt key (secret, ns)
// would otherwise silently fall back to a default and read a different Secret
// than the author meant. Keys are matched without regard to case, as
// encoding/json does, so nameSpace is read as namespace rather than refused.
func parseKubeconfigProviderConfig(raw []byte) (*v1beta1.KubeconfigCredential, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, fmt.Errorf("must be a JSON object with secretRef, got nothing")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var cfg *kubeconfigProviderConfig
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("provider %q takes only secretRef with name, namespace and key: %w", ProviderNameKubeconfig, err)
	}
	if cfg == nil {
		return nil, fmt.Errorf("must be a JSON object with secretRef, got null")
	}
	if dec.More() {
		return nil, fmt.Errorf("must be a single JSON object")
	}
	if cfg.SecretRef == nil {
		return nil, fmt.Errorf("secretRef is required for provider %q", ProviderNameKubeconfig)
	}
	return &v1beta1.KubeconfigCredential{SecretRef: *cfg.SecretRef}, nil
}
