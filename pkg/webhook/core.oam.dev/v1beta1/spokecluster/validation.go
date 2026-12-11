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

// Package spokecluster holds the pure validation and defaulting rules for the
// SpokeCluster CR, shared by the validating and mutating admission handlers.
package spokecluster

import (
	"fmt"
	"slices"
	"strings"
	"time"

	utilvalidation "k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/oam-dev/kubevela/apis/core.oam.dev/v1beta1"
	"github.com/oam-dev/kubevela/pkg/multicluster"
	"github.com/oam-dev/kubevela/pkg/spokecluster/credential"
)

// Validate checks a SpokeCluster against the admission policy rules that the
// structural schema cannot express: connect, provision or adopt mode, the reserved
// cluster name, the credential union's exactly-one-arm and per-provider required
// fields, same-namespace kubeconfig secretRef, and infraProvisioning required
// in provision and adopt modes and forbidden in connect, and a bootstrap block
// that names its ClusterPlane. blueprintRef and rolloutStrategyRef are accepted
// and ignored. It looks at one object only; the
// mode transition rule on update lives in ValidateTransition. It has no client or
// context dependency so it can run identically in the webhook and in tests.
//
// For the credentialProvider arm it checks the envelope only: a name in the
// form of a DNS label other than kubeconfig, a config that is a JSON object,
// and config sources that each set one reference. Whether the config fits the
// provider is a question for the provider's schema, which needs a read of the
// provider registration and so lives in the validating handler.
func Validate(sc *v1beta1.SpokeCluster) field.ErrorList {
	var errs field.ErrorList

	switch sc.Spec.Mode {
	case v1beta1.SpokeClusterModeConnect, v1beta1.SpokeClusterModeProvision, v1beta1.SpokeClusterModeAdopt:
	default:
		errs = append(errs, field.Invalid(field.NewPath("spec", "mode"), sc.Spec.Mode,
			"mode must be 'connect', 'provision' or 'adopt'"))
	}

	if sc.Name == multicluster.ClusterLocalName {
		errs = append(errs, field.Invalid(field.NewPath("metadata", "name"), sc.Name,
			"name must not be the reserved local cluster name"))
	}
	if strings.HasPrefix(sc.Name, credential.ProviderRegistrationNamePrefix) {
		errs = append(errs, field.Invalid(field.NewPath("metadata", "name"), sc.Name,
			"name must not start with "+credential.ProviderRegistrationNamePrefix+", which is reserved for credential provider registrations"))
	}

	errs = append(errs, validateCredential(sc.Namespace, sc.Spec.Credential)...)
	// Checked for every credential type, although only provider spokes use them: a
	// kubeconfig spoke that later moves to a provider then carries no invalid value.
	errs = append(errs, ValidateSettingAnnotations(sc.Annotations)...)

	// infraProvisioning belongs to the modes where the hub manages infrastructure:
	// provision, where it is the blueprint the hub renders to create the cluster,
	// and adopt, where it describes a cluster that already exists so the hub can
	// take it over. In connect it is forbidden, so a stored object never implies
	// infrastructure management the hub is not going to do.
	//
	// The CRD carries the same two rules in CEL so they hold with the webhook
	// off. The mode and forbidden-in-connect messages match the CEL messages
	// exactly; the required check is stricter here (it also rejects an empty
	// name) and its message differs. The error path is deliberately the leaf,
	// spec.infraProvisioning.blueprintRef.name, whichever level is missing, so
	// the table test and kubectl output stay uniform.
	switch sc.Spec.Mode {
	case v1beta1.SpokeClusterModeProvision, v1beta1.SpokeClusterModeAdopt:
		if sc.Spec.InfraProvisioning == nil || sc.Spec.InfraProvisioning.BlueprintRef == nil ||
			sc.Spec.InfraProvisioning.BlueprintRef.Name == "" {
			errs = append(errs, field.Required(field.NewPath("spec", "infraProvisioning", "blueprintRef", "name"),
				"modes 'provision' and 'adopt' require the blueprint that describes the cluster"))
		}
	default:
		if sc.Spec.InfraProvisioning != nil {
			errs = append(errs, field.Forbidden(field.NewPath("spec", "infraProvisioning"),
				"infraProvisioning is only read in modes 'provision' and 'adopt'"))
		}
	}

	// bootstrap is valid in every mode; its only rule is that it names a plane, which
	// the CRD also enforces (required plus minLength) so it holds with the webhook off.
	if sc.Spec.Bootstrap != nil && sc.Spec.Bootstrap.PlaneRef.Name == "" {
		errs = append(errs, field.Required(field.NewPath("spec", "bootstrap", "planeRef", "name"),
			"bootstrap requires the ClusterPlane to render"))
	}

	return errs
}

// minSettingInterval is the shortest token refresh interval and describe
// interval a SpokeCluster may ask for.
const minSettingInterval = time.Minute

// ValidateSettingAnnotations checks the provider spoke settings a SpokeCluster
// carries as annotations. Each must be a Go duration. The token refresh
// interval and the describe interval must be at least one minute, and the CA
// retention must not be negative (0 drops old CAs at once). An absent
// annotation is fine: the hub default applies.
func ValidateSettingAnnotations(annotations map[string]string) field.ErrorList {
	var errs field.ErrorList
	for _, key := range credential.SettingAnnotations {
		value, ok := annotations[key]
		if !ok {
			continue
		}
		path := field.NewPath("metadata", "annotations").Key(key)
		d, err := time.ParseDuration(value)
		switch {
		case err != nil:
			errs = append(errs, field.Invalid(path, value,
				fmt.Sprintf("annotation %s must be a Go duration such as 10m or 1h30m", key)))
		case key == credential.AnnotationCARetention && d < 0:
			errs = append(errs, field.Invalid(path, value,
				fmt.Sprintf("annotation %s must be 0 or more", key)))
		case key != credential.AnnotationCARetention && d < minSettingInterval:
			errs = append(errs, field.Invalid(path, value,
				fmt.Sprintf("annotation %s must be at least %s", key, minSettingInterval)))
		}
	}
	return errs
}

// ValidateTransition enforces the mode state machine on update. connect may become
// adopt (bring an attached cluster under management); provision may become adopt (the
// honest mode after a retain and re-create); provision or adopt may become connect
// (release: the hub stops managing the infrastructure). Everything else is refused:
// connect to provision would try to create a cluster that exists, adopt to provision
// would claim the hub created it. The CRD carries the same rule in CEL.
func ValidateTransition(old, cur *v1beta1.SpokeCluster) field.ErrorList {
	if old == nil || old.Spec.Mode == cur.Spec.Mode {
		return nil
	}
	allowed := map[v1beta1.SpokeClusterMode][]v1beta1.SpokeClusterMode{
		v1beta1.SpokeClusterModeConnect:   {v1beta1.SpokeClusterModeAdopt},
		v1beta1.SpokeClusterModeProvision: {v1beta1.SpokeClusterModeAdopt, v1beta1.SpokeClusterModeConnect},
		v1beta1.SpokeClusterModeAdopt:     {v1beta1.SpokeClusterModeConnect},
	}
	if slices.Contains(allowed[old.Spec.Mode], cur.Spec.Mode) {
		return nil
	}
	return field.ErrorList{field.Forbidden(field.NewPath("spec", "mode"),
		fmt.Sprintf("mode may not change from %q to %q; allowed: connect to adopt, provision to adopt, provision or adopt to connect (release)", old.Spec.Mode, cur.Spec.Mode))}
}

// validateCredential enforces the discriminated union: exactly the arm named
// by type is set (every other arm is forbidden), plus the per-provider required
// fields. spokeNamespace is the SpokeCluster's own namespace and is used to
// reject cross-namespace kubeconfig secretRef (confused-deputy Secret reads).
func validateCredential(spokeNamespace string, cred v1beta1.CredentialSpec) field.ErrorList {
	credPath := field.NewPath("spec", "credential")
	var errs field.ErrorList

	// Forbid the arm that does not match the selected type, so a stored spec never
	// carries a stray arm.
	arms := []struct {
		name string
		set  bool
	}{
		{"kubeconfig", cred.Kubeconfig != nil},
		{"credentialProvider", cred.CredentialProvider != nil},
	}
	for _, arm := range arms {
		if arm.set && arm.name != string(cred.Type) {
			errs = append(errs, field.Forbidden(credPath.Child(arm.name),
				fmt.Sprintf("%s must not be set when type is '%s'", arm.name, cred.Type)))
		}
	}

	switch cred.Type {
	case v1beta1.CredentialTypeKubeconfig:
		if cred.Kubeconfig == nil {
			errs = append(errs, field.Required(credPath.Child("kubeconfig"), "kubeconfig is required when type is 'kubeconfig'"))
		} else {
			errs = append(errs, validateKubeconfigCredential(spokeNamespace, credPath.Child("kubeconfig"), cred.Kubeconfig)...)
		}

	case v1beta1.CredentialTypeCredentialProvider:
		if cred.CredentialProvider == nil {
			errs = append(errs, field.Required(credPath.Child("credentialProvider"), "credentialProvider is required when type is 'credentialProvider'"))
		} else {
			errs = append(errs, validateProviderCredential(credPath.Child("credentialProvider"), cred)...)
		}

	default:
		errs = append(errs, field.NotSupported(credPath.Child("type"), cred.Type,
			[]string{string(v1beta1.CredentialTypeKubeconfig), string(v1beta1.CredentialTypeCredentialProvider)}))
	}

	return errs
}

// validateProviderCredential checks the envelope of the credentialProvider arm.
// The name is free text in the form of a DNS label: there is no fixed list of
// providers, and the name is also a label value on the provider registration.
// kubeconfig is reserved for the kubeconfig arm.
func validateProviderCredential(providerPath *field.Path, cred v1beta1.CredentialSpec) field.ErrorList {
	var errs field.ErrorList
	p := cred.CredentialProvider
	switch msgs := utilvalidation.IsDNS1123Label(p.Name); {
	case p.Name == "":
		errs = append(errs, field.Required(providerPath.Child("name"), "name is required"))
	case len(msgs) > 0:
		errs = append(errs, field.Invalid(providerPath.Child("name"), p.Name,
			"name must be a DNS label: "+strings.Join(msgs, "; ")))
	case p.Name == credential.ProviderNameKubeconfig:
		errs = append(errs, field.Invalid(providerPath.Child("name"), p.Name,
			"kubeconfig is reserved and cannot be a credential provider name; use type kubeconfig instead"))
	default:
		// The translation the controller runs before it writes the gateway
		// Secret; a config that is not a JSON object fails here, not there.
		if _, err := credential.ProviderRefFor(cred); err != nil {
			errs = append(errs, field.Invalid(providerPath.Child("config"), "<config>", err.Error()))
		}
	}
	for i, src := range p.ConfigFrom {
		srcPath := providerPath.Child("configFrom").Index(i)
		ref := src.ConfigMapRef
		if (src.ConfigMapRef == nil) == (src.SecretRef == nil) {
			errs = append(errs, field.Invalid(srcPath, "<configSource>", "exactly one of configMapRef and secretRef must be set"))
			continue
		}
		refPath := srcPath.Child("configMapRef")
		if ref == nil {
			ref, refPath = src.SecretRef, srcPath.Child("secretRef")
		}
		if ref.Name == "" {
			errs = append(errs, field.Required(refPath.Child("name"), "name is required"))
		}
	}
	return errs
}

// validateKubeconfigCredential checks the kubeconfig arm's required fields and
// the same-namespace secretRef policy. An empty secretRef.namespace is fine:
// Materialize falls back to the SpokeCluster's namespace. An explicit value that
// differs lets any principal who can create a SpokeCluster coerce the
// controller's cluster-wide Secret read into an exfil of another namespace's
// credential, so it is forbidden here.
func validateKubeconfigCredential(spokeNamespace string, kubePath *field.Path, kc *v1beta1.KubeconfigCredential) field.ErrorList {
	var errs field.ErrorList
	if kc.SecretRef.Name == "" {
		errs = append(errs, field.Required(kubePath.Child("secretRef", "name"), "secretRef.name is required"))
	}
	if ns := kc.SecretRef.Namespace; ns != "" && ns != spokeNamespace {
		errs = append(errs, field.Forbidden(kubePath.Child("secretRef", "namespace"),
			fmt.Sprintf("cross-namespace secretRef is not permitted (SpokeCluster is in %q, secretRef.namespace is %q); omit namespace to use the SpokeCluster's namespace", spokeNamespace, ns)))
	}
	return errs
}

// Default applies the one default the CRD schema cannot express:
// kubeconfig.secretRef.key. mode, the probe intervals, and deletionPolicy all
// carry +kubebuilder:default markers, so the apiserver already fills them when
// they are absent. Re-setting them here would only diverge from schema-only
// admission by overwriting an explicit (invalid) zero value and masking it, so
// they are deliberately left to the schema.
func Default(sc *v1beta1.SpokeCluster) {
	// secretRef.namespace is intentionally left untouched: the fallback to the
	// SpokeCluster's own namespace happens at credential resolve time, not here.
	// An empty secretRef.name may mean the request has no secretRef at all. A patch that
	// adds secretRef.key would then name a parent that does not exist and fail to apply,
	// hiding the schema's "secretRef: Required value" behind a patch error.
	if sc.Spec.Credential.Type == v1beta1.CredentialTypeKubeconfig && sc.Spec.Credential.Kubeconfig != nil &&
		sc.Spec.Credential.Kubeconfig.SecretRef.Name != "" {
		if sc.Spec.Credential.Kubeconfig.SecretRef.Key == "" {
			sc.Spec.Credential.Kubeconfig.SecretRef.Key = credential.DefaultKubeconfigSecretKey
		}
	}
}
