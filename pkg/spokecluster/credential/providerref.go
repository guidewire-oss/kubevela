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

// The names below are the contract with cluster-gateway for a provider spoke.
// They are local constants on purpose: the cluster-gateway Go module pinned in
// go.mod predates the Provider credential type, and the pin must not move just
// to import four strings.
const (
	// GatewayCredentialTypeProvider is the value of the gateway Secret label
	// cluster.core.oam.dev/cluster-credential-type for a provider spoke. A
	// cluster-gateway that does not know it refuses the Secret, which is the
	// safe outcome: an existing value with no ca.crt would skip TLS verification.
	GatewayCredentialTypeProvider = "Provider"

	// GatewayEndpointTypeConst is the value of the gateway Secret label
	// cluster.core.oam.dev/cluster-endpoint-type that a provider spoke carries.
	// The Secret has no endpoint key, and the VirtualClusterClient of the
	// cluster-gateway module pinned in go.mod refuses a Secret that has neither
	// an endpoint nor this label: `vela cluster list` would leave the spoke out
	// and a topology policy could not target it. With the label that client
	// accepts the Secret and shows "Const" where the endpoint would be.
	GatewayEndpointTypeConst = "Const"

	// GatewaySecretKeyProvider is the gateway Secret data key holding the
	// provider name.
	GatewaySecretKeyProvider = "provider"
	// GatewaySecretKeyProviderConfig is the gateway Secret data key holding the
	// provider config as compact JSON.
	GatewaySecretKeyProviderConfig = "provider-config"

	// LabelKeyProviderRegistration labels the ConfigMap that registers a
	// provider with cluster-gateway. Its value is the provider name.
	LabelKeyProviderRegistration = "cluster.core.oam.dev/cluster-credential-plugin"
	// RegistrationKeyTemplate is the registration ConfigMap data key holding
	// the provider's CUE schema.
	RegistrationKeyTemplate = "template.cue"
	// RegistrationSchemaPath is the CUE definition in the template that a
	// provider config must unify with.
	RegistrationSchemaPath = "#ProviderConfig"

	// ProviderNameAWS is the provider the typed aws arm is translated to.
	ProviderNameAWS = "aws"
)

// ProviderRef is the generic form of a provider spoke's credential: the
// provider to ask and the config to hand it. It holds no credential.
type ProviderRef struct {
	// Name is the provider name, as registered with cluster-gateway.
	Name string
	// Config is the provider config as compact JSON with sorted keys, so the
	// same spec always produces the same bytes. cluster-gateway keys its
	// credential cache on a hash of this value.
	Config []byte
}

// awsProviderConfig is the config the aws provider takes. authMode is left out:
// the provider's own identity decides it.
type awsProviderConfig struct {
	ClusterName string `json:"clusterName"`
	Region      string `json:"region"`
	RoleARN     string `json:"roleArn"`
	ExternalID  string `json:"externalId"`
}

// ProviderRefFor returns the generic provider form of a credential, or nil when
// the credential is not resolved by a provider that cluster-gateway calls (the
// built-in kubeconfig provider in either spelling, and the types admission
// rejects). Most callers want EffectiveCredential, which covers both cases.
//
// The typed aws arm is translated to provider "aws". The stored object is never
// changed.
//
// An error means the credential names a provider but cannot be translated: a
// missing arm, an empty name, or a config that is not a JSON object.
func ProviderRefFor(cred v1beta1.CredentialSpec) (*ProviderRef, error) {
	switch cred.Type {
	case v1beta1.CredentialTypeProvider:
		if cred.Provider == nil {
			return nil, fmt.Errorf("credential.provider is required when type is provider")
		}
		if cred.Provider.Name == "" {
			return nil, fmt.Errorf("credential.provider.name is required")
		}
		if cred.Provider.Name == ProviderNameKubeconfig {
			// Built in: resolved in this process, never by cluster-gateway.
			return nil, nil
		}
		config, err := canonicalJSONObject(cred.Provider.Config.Raw)
		if err != nil {
			return nil, fmt.Errorf("credential.provider.config: %w", err)
		}
		return &ProviderRef{Name: cred.Provider.Name, Config: config}, nil
	case v1beta1.CredentialTypeAWS:
		if cred.AWS == nil {
			return nil, fmt.Errorf("credential.aws is required when type is aws")
		}
		config, err := json.Marshal(awsProviderConfig{
			ClusterName: cred.AWS.ClusterName,
			Region:      cred.AWS.Region,
			RoleARN:     cred.AWS.RoleARN,
			ExternalID:  cred.AWS.ExternalID,
		})
		if err != nil {
			return nil, fmt.Errorf("credential.aws: %w", err)
		}
		// Through the same canonical form as the generic arm, so a typed aws
		// spoke and the equivalent provider spoke write the same bytes.
		config, err = canonicalJSONObject(config)
		if err != nil {
			return nil, fmt.Errorf("credential.aws: %w", err)
		}
		return &ProviderRef{Name: ProviderNameAWS, Config: config}, nil
	default:
		return nil, nil
	}
}

// canonicalJSONObject re-encodes a JSON object compactly with sorted keys.
// Numbers are kept as written rather than passed through float64.
func canonicalJSONObject(raw []byte) ([]byte, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, fmt.Errorf("must be a JSON object, got nothing")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var obj map[string]interface{}
	if err := dec.Decode(&obj); err != nil {
		return nil, fmt.Errorf("must be a JSON object: %w", err)
	}
	if obj == nil {
		return nil, fmt.Errorf("must be a JSON object, got null")
	}
	if dec.More() {
		return nil, fmt.Errorf("must be a single JSON object")
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	// A role ARN or an external ID may hold &, < or >; keep them readable.
	enc.SetEscapeHTML(false)
	if err := enc.Encode(obj); err != nil {
		return nil, err
	}
	return bytes.TrimRight(out.Bytes(), "\n"), nil
}
