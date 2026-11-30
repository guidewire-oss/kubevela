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
	"net/http"

	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/webhook"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/oam-dev/kubevela/apis/core.oam.dev/v1beta1"
	"github.com/oam-dev/kubevela/pkg/multicluster"
	"github.com/oam-dev/kubevela/pkg/spokecluster/credential"
)

var _ admission.Handler = &ValidatingHandler{}

// ValidatingHandler validates SpokeCluster resources on Create and Update.
// Client is an uncached reader (typically mgr.GetAPIReader()) so uniqueness
// checks see SpokeClusters that were just admitted and are not yet in the
// informer cache.
//
// GatewayNamespace is the cluster-gateway Secret namespace, where provider
// registrations live. Empty means the provider config is not checked against a
// schema, which keeps a handler built directly in a test working.
type ValidatingHandler struct {
	Client           client.Reader
	Decoder          admission.Decoder
	GatewayNamespace string
}

// Handle validates the SpokeCluster carried by the admission request.
func (h *ValidatingHandler) Handle(ctx context.Context, req admission.Request) admission.Response {
	if req.Resource.String() != v1beta1.SpokeClusterGVR.String() {
		return admission.Errored(http.StatusBadRequest, fmt.Errorf("expect resource to be %s", v1beta1.SpokeClusterGVR))
	}

	if req.Operation == admissionv1.Create || req.Operation == admissionv1.Update {
		sc := &v1beta1.SpokeCluster{}
		if err := h.Decoder.Decode(req, sc); err != nil {
			return admission.Errored(http.StatusBadRequest, err)
		}
		if errs := Validate(sc); len(errs) > 0 {
			return admission.Denied(errs.ToAggregate().Error())
		}
		if errs := h.validateClusterScopedUniqueness(ctx, sc); len(errs) > 0 {
			return admission.Denied(errs.ToAggregate().Error())
		}
		warnings, err := h.validateProviderConfig(ctx, sc)
		if err != nil {
			return admission.Denied(err.Error())
		}
		return admission.ValidationResponse(true, "").WithWarnings(warnings...)
	}

	return admission.ValidationResponse(true, "")
}

// validateProviderConfig checks a provider spoke's config against the CUE
// schema in the provider's registration. The typed aws arm is checked the same
// way, as provider "aws".
//
// An error refuses the SpokeCluster. A warning admits it: that is the outcome
// whenever there is no usable schema to check against (the provider is not
// registered, is registered twice, or its registration carries no schema). The
// provider checks the config again on every request with the schema built into
// it, so admitting here never lets a bad config reach a cloud.
func (h *ValidatingHandler) validateProviderConfig(ctx context.Context, sc *v1beta1.SpokeCluster) ([]string, error) {
	ref, err := credential.ProviderRefFor(sc.Spec.Credential)
	if err != nil {
		return nil, err
	}
	if ref == nil || h.Client == nil || h.GatewayNamespace == "" {
		return nil, nil
	}
	list := &corev1.ConfigMapList{}
	if err := h.Client.List(ctx, list, client.InNamespace(h.GatewayNamespace),
		client.MatchingLabels{credential.LabelKeyProviderRegistration: ref.Name}); err != nil {
		return nil, fmt.Errorf("failed to look up the registration of provider %q in namespace %q: %w", ref.Name, h.GatewayNamespace, err)
	}
	notChecked := func(why string) []string {
		return []string{fmt.Sprintf("provider %q %s; the provider config was not checked at admission", ref.Name, why)}
	}
	switch len(list.Items) {
	case 0:
		return notChecked(fmt.Sprintf("is not registered (no ConfigMap labelled %s=%s in namespace %q); the SpokeCluster will report ProviderNotRegistered until the provider is installed",
			credential.LabelKeyProviderRegistration, ref.Name, h.GatewayNamespace)), nil
	case 1:
	default:
		return notChecked(fmt.Sprintf("has %d registrations in namespace %q; cluster-gateway uses none of them until one is left",
			len(list.Items), h.GatewayNamespace)), nil
	}
	registration := &list.Items[0]
	template := registration.Data[credential.RegistrationKeyTemplate]
	if template == "" {
		return notChecked(fmt.Sprintf("registration %s/%s has no %s",
			registration.Namespace, registration.Name, credential.RegistrationKeyTemplate)), nil
	}
	schemaErr, configErr := credential.CheckProviderConfig(template, ref.Config)
	if schemaErr != nil {
		return notChecked(fmt.Sprintf("registration %s/%s has an unusable schema (%v)",
			registration.Namespace, registration.Name, schemaErr)), nil
	}
	if configErr != nil {
		path := field.NewPath("spec", "credential", string(sc.Spec.Credential.Type))
		if sc.Spec.Credential.Type == v1beta1.CredentialTypeProvider {
			path = path.Child("config")
		}
		return nil, fmt.Errorf("%s: does not match the schema of provider %q: %w", path, ref.Name, configErr)
	}
	return nil, nil
}

// validateClusterScopedUniqueness enforces the two identity constraints that
// span namespaces: SpokeCluster metadata.name (gateway Secret key), and the
// roleArn of a provider spoke, which no other SpokeCluster of the same provider
// may use (see checkUniqueProviderRole). The provider's allowlist is the second
// control on the role.
func (h *ValidatingHandler) validateClusterScopedUniqueness(ctx context.Context, sc *v1beta1.SpokeCluster) field.ErrorList {
	if h.Client == nil {
		return nil
	}
	list := &v1beta1.SpokeClusterList{}
	if err := h.Client.List(ctx, list); err != nil {
		return field.ErrorList{field.InternalError(field.NewPath("metadata", "name"),
			fmt.Errorf("failed to list SpokeClusters for uniqueness checks: %w", err))}
	}
	if errs := checkUniqueName(sc, list); len(errs) > 0 {
		return errs
	}
	return checkUniqueProviderRole(sc, list)
}

// providerRole returns the provider name and the roleArn of a provider spoke, typed aws
// arm included. It returns an empty role for every other credential, and for a provider
// whose config has no roleArn string.
func providerRole(cred v1beta1.CredentialSpec) (provider, roleARN string) {
	ref, err := credential.ProviderRefFor(cred)
	if err != nil || ref == nil {
		return "", ""
	}
	var config struct {
		RoleARN string `json:"roleArn"`
	}
	if err := json.Unmarshal(ref.Config, &config); err != nil {
		return "", ""
	}
	return ref.Name, config.RoleARN
}

// checkUniqueProviderRole refuses a provider spoke whose roleArn is already used by
// another SpokeCluster of the same provider. Without it, a tenant who can create a
// SpokeCluster could name the role of another tenant's spoke and reach that cluster
// through the hub's identity. The provider's allowlist is the second control, but an
// allowlist entry that is an exact ARN does not bind the role to one cluster.
//
// The check reads one conventional field, roleArn, and no other part of the config, so it
// needs no knowledge of a provider's schema. A provider that names its identity
// differently is not covered here and must rely on a cluster-bound allowlist.
func checkUniqueProviderRole(sc *v1beta1.SpokeCluster, list *v1beta1.SpokeClusterList) field.ErrorList {
	provider, roleARN := providerRole(sc.Spec.Credential)
	if roleARN == "" {
		return nil
	}
	for i := range list.Items {
		other := &list.Items[i]
		if other.Namespace == sc.Namespace && other.Name == sc.Name {
			continue
		}
		otherProvider, otherRole := providerRole(other.Spec.Credential)
		if otherProvider != provider || otherRole != roleARN {
			continue
		}
		path := field.NewPath("spec", "credential", string(sc.Spec.Credential.Type))
		if sc.Spec.Credential.Type == v1beta1.CredentialTypeProvider {
			path = path.Child("config")
		}
		return field.ErrorList{field.Duplicate(path.Child("roleArn"),
			fmt.Sprintf("roleArn %q is already used by SpokeCluster %s/%s; each spoke must use a distinct role so a tenant cannot share another spoke's AssumeRole target",
				roleARN, other.Namespace, other.Name))}
	}
	return nil
}

func checkUniqueName(sc *v1beta1.SpokeCluster, list *v1beta1.SpokeClusterList) field.ErrorList {
	for i := range list.Items {
		other := &list.Items[i]
		if other.Name != sc.Name {
			continue
		}
		if other.Namespace == sc.Namespace {
			continue
		}
		return field.ErrorList{field.Duplicate(field.NewPath("metadata", "name"),
			fmt.Sprintf("SpokeCluster name %q is already used by %s/%s; names must be unique cluster-wide because the gateway Secret is keyed by name alone",
				sc.Name, other.Namespace, other.Name))}
	}
	return nil
}

// RegisterValidatingHandler registers the SpokeCluster validating webhook on
// the given manager's webhook server.
func RegisterValidatingHandler(mgr manager.Manager) {
	mgr.GetWebhookServer().Register("/validating-core-oam-dev-v1beta1-spokeclusters", &webhook.Admission{
		Handler: &ValidatingHandler{
			Client:  mgr.GetAPIReader(),
			Decoder: admission.NewDecoder(mgr.GetScheme()),
			// Resolved by the caller before the manager is built (see
			// cmd/cluster-core/app), so it is final by the time this runs.
			GatewayNamespace: multicluster.ClusterGatewaySecretNamespace,
		},
	})
}
