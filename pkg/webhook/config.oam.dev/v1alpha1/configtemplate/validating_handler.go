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

package configtemplate

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"slices"

	"github.com/oam-dev/kubevela/pkg/cue/nesting"

	"cuelang.org/go/cue"
	admissionv1 "k8s.io/api/admission/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/webhook"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	configv1alpha1 "github.com/oam-dev/kubevela/apis/config.oam.dev/v1alpha1"
	"github.com/oam-dev/kubevela/apis/types"
	"github.com/oam-dev/kubevela/pkg/auth"
	legacyconfig "github.com/oam-dev/kubevela/pkg/config"
	"github.com/oam-dev/kubevela/pkg/config/clusterinfo"
	"github.com/oam-dev/kubevela/pkg/config/writer"
	"github.com/oam-dev/kubevela/pkg/cue/script"
	"github.com/oam-dev/kubevela/pkg/utils"
)

var configTemplateGVR = configv1alpha1.ConfigTemplateGVR

// ValidatingHandler validates ConfigTemplate resources.
type ValidatingHandler struct {
	Decoder admission.Decoder
	// Client runs the SubjectAccessReview the endpoint rule needs.
	Client client.Client
	// ControllerUser is the controller's own identity. Its requests (the startup sweep's
	// adoption of legacy templates) have no user behind them to ask about an endpoint.
	ControllerUser string
}

var _ admission.Handler = &ValidatingHandler{}

func (h *ValidatingHandler) Handle(ctx context.Context, req admission.Request) admission.Response {
	// CUE's parser recurses once per level of nesting, and a deep enough template overflows the
	// stack, which no recover catches: refuse one before anything parses it.
	if req.Object.Raw != nil {
		if err := nesting.CheckJSONStrings(req.Object.Raw, nesting.MaxDepth); err != nil {
			return admission.Denied(fmt.Sprintf("%s (requestUID=%s)", err.Error(), req.UID))
		}
	}
	if req.Resource.String() != configTemplateGVR.String() {
		return admission.Errored(http.StatusBadRequest, fmt.Errorf("expect resource to be %s", configTemplateGVR))
	}
	if req.Operation != admissionv1.Create && req.Operation != admissionv1.Update {
		return admission.ValidationResponse(true, "")
	}

	obj := &configv1alpha1.ConfigTemplate{}
	if err := h.Decoder.Decode(req, obj); err != nil {
		return admission.Errored(http.StatusBadRequest, err)
	}
	// The stored object, on an update. One that cannot be read leaves old nil, and the
	// update is judged as strictly as a create.
	var old *configv1alpha1.ConfigTemplate
	if req.Operation == admissionv1.Update && len(req.OldObject.Raw) > 0 {
		old = &configv1alpha1.ConfigTemplate{}
		if err := h.Decoder.DecodeRaw(req.OldObject, old); err != nil {
			old = nil
		}
	}
	// The grandfathered bindings are written once, when migration creates the template; an
	// update may drop entries, never add them, or anyone who may update a template could
	// exempt a config from the access review.
	if old != nil {
		before := legacyconfig.GrandfatheredOf(old.Annotations)
		for _, entry := range legacyconfig.GrandfatheredOf(obj.Annotations) {
			if !slices.Contains(before, entry) {
				return admission.Denied(fmt.Sprintf("config template %s/%s: %s may lose entries but not gain them: %s was not bound to the template when migration adopted it; grant get on the template instead",
					obj.Namespace, obj.Name, legacyconfig.AnnotationGrandfatheredConfigs, entry))
			}
		}
	}
	// sensitive is one-way (issue #7410 section 7). The CRD's transition rule refuses the same
	// update before this webhook is called wherever the API server evaluates it (Kubernetes
	// 1.25+); this is the layer where it does not. No exemption: not for the controller, not for
	// a template being deleted (its finalizer removals leave the spec alone).
	if old != nil && old.Spec.Sensitive && !obj.Spec.Sensitive {
		return admission.Denied(legacyconfig.SensitiveTurnedOffError(obj.Namespace, obj.Name).Error())
	}
	// An object being deleted loses its finalizers through updates, and refusing those would
	// leave it Terminating. Only metadata may change then: a spec edit is judged as any other.
	if obj.DeletionTimestamp != nil && old != nil && reflect.DeepEqual(old.Spec, obj.Spec) {
		return admission.ValidationResponse(true, "")
	}

	// A system template lives in vela-system (issue #7410 section 6). CEL cannot say so, it
	// cannot read metadata.namespace; this is the one admission-time place. The CLI refuses
	// the same template before it writes, with the same words, and the ConfigTemplate
	// controller marks one that got through with the webhooks off. A template already
	// misplaced may still be edited, relabelled or fixed: its controller reports it, and every
	// reader treats it as namespace-scoped.
	if legacyconfig.SystemScopeMisplaced(obj.Namespace, obj.Spec.Scope) && (old == nil || !legacyconfig.SystemScopeMisplaced(old.Namespace, old.Spec.Scope)) {
		return admission.Denied(legacyconfig.SystemScopePlacementError(obj.Namespace, obj.Name).Error())
	}

	if denied, err := h.extensionDenial(ctx, obj); err != nil {
		return admission.Errored(http.StatusInternalServerError, err)
	} else if denied != "" {
		return admission.Denied(denied)
	}

	// One parse of the template serves every check on its nacos block. A template that
	// does not compile is admitted, as before: the ConfigTemplate controller reports that
	// through status.phase=Error.
	v, err := script.CUE(obj.Spec.Template).ParseToValueWithCueX(ctx)
	if err != nil {
		return admission.ValidationResponse(true, "")
	}
	template := v.LookupPath(cue.ParsePath("template"))

	if denied, err := h.redeclaredDenial(ctx, obj, template); err != nil {
		return admission.Errored(http.StatusInternalServerError, err)
	} else if denied != "" {
		return admission.Denied(denied)
	}

	// The shape of the nacos block is admission's question, so the mistake shows at apply
	// time rather than on the first Config made from the template. Whether the endpoint
	// config exists is reconcile-time, reported through the Config's NacosSynced condition.
	// The Config reconciler repeats this check (writer.ValidateTemplate), so a cluster
	// running without the webhooks gets the message on the Config instead.
	if err := writer.ValidateExpandedWriter(template); err != nil {
		return admission.Denied(err.Error())
	}

	// The endpoint rule judges template text, so it runs when the text is new: on create, or
	// on an update that changes it. A template admitted before the rule is not re-validated by
	// a label edit; the Config reconciler checks what such a template renders.
	if old != nil && old.Spec.Template == obj.Spec.Template {
		return admission.ValidationResponse(true, "")
	}
	if err := writer.ValidateEndpointNamespace(template); err != nil {
		return admission.Denied(err.Error())
	}
	// The nacos block names the endpoint Secret the controller publishes with, read with the
	// controller's permissions. One in the template's own namespace or in vela-system (the
	// default, the shared endpoints) is free; one anywhere else only if the requesting user may
	// read that Secret. The controller's own request has no user to ask, so for it a foreign
	// endpoint is a refusal.
	endpoint := foreignNacosEndpoint(template, obj.Namespace)
	if endpoint == nil {
		return admission.ValidationResponse(true, "")
	}
	denied := fmt.Sprintf("config template %s/%s names the nacos endpoint %s/%s in another namespace, which %s may not read; grant get on that Secret, or name an endpoint in %s or in %s",
		obj.Namespace, obj.Name, endpoint.Namespace, endpoint.Name, req.UserInfo.Username, obj.Namespace, types.DefaultKubeVelaNS)
	if h.ControllerUser != "" && req.UserInfo.Username == h.ControllerUser {
		return admission.Denied(denied + "; the controller writes with no user to ask, so apply this template as a user who may")
	}
	allowed, err := auth.UserCan(ctx, h.Client, req.UserInfo, authorizationv1.ResourceAttributes{
		Verb: "get", Group: "", Version: "v1", Resource: "secrets", Namespace: endpoint.Namespace, Name: endpoint.Name,
	})
	if err != nil {
		return admission.Errored(http.StatusInternalServerError, err)
	}
	if !allowed {
		return admission.Denied(denied)
	}
	return admission.ValidationResponse(true, "")
}

// extensionDenial is the refusal of a template labelled config.oam.dev/extends that is
// not the one extension of cluster-info: it extends cluster-info, lives in vela-system
// beside it, and no other template extends it already.
func (h *ValidatingHandler) extensionDenial(ctx context.Context, obj *configv1alpha1.ConfigTemplate) (string, error) {
	target, ok := obj.Labels[clusterinfo.LabelExtends]
	if !ok {
		return "", nil
	}
	ns := clusterinfo.Namespace()
	switch {
	case target != clusterinfo.Name:
		return fmt.Sprintf("config template %s/%s: %s=%s names a template that cannot be extended; only %s can", obj.Namespace, obj.Name, clusterinfo.LabelExtends, target, clusterinfo.Name), nil
	case obj.Namespace != ns:
		return fmt.Sprintf("config template %s/%s: an extension of %s lives in %s, beside it", obj.Namespace, obj.Name, clusterinfo.Name, ns), nil
	case obj.Name == clusterinfo.Name:
		return fmt.Sprintf("config template %s/%s cannot extend itself", obj.Namespace, obj.Name), nil
	}
	exts, err := clusterinfo.Extensions(ctx, h.Client)
	if err != nil {
		return "", err
	}
	for _, ext := range exts {
		if ext.Name != obj.Name {
			return fmt.Sprintf("config template %s/%s: %s/%s already extends %s/%s, and only one template may", obj.Namespace, obj.Name, ext.Namespace, ext.Name, ns, clusterinfo.Name), nil
		}
	}
	return "", nil
}

// redeclaredDenial is the refusal of a cluster-info extension whose parameter declares
// a field the base declares: an extension only adds fields. A base not installed, or
// not compiling, is not compared; resolving the template checks again.
func (h *ValidatingHandler) redeclaredDenial(ctx context.Context, obj *configv1alpha1.ConfigTemplate, template cue.Value) (string, error) {
	if obj.Labels[clusterinfo.LabelExtends] != clusterinfo.Name {
		return "", nil
	}
	var base configv1alpha1.ConfigTemplate
	if err := h.Client.Get(ctx, client.ObjectKey{Namespace: clusterinfo.Namespace(), Name: clusterinfo.Name}, &base); err != nil {
		return "", client.IgnoreNotFound(err)
	}
	baseVal, err := script.CUE(base.Spec.Template).ParseToValueWithCueX(ctx)
	if err != nil {
		return "", nil
	}
	redeclared, err := clusterinfo.Redeclared(baseVal.LookupPath(cue.ParsePath("template.parameter")), template.LookupPath(cue.ParsePath("parameter")))
	if err != nil {
		return fmt.Sprintf("config template %s/%s: %v", obj.Namespace, obj.Name, err), nil
	}
	if len(redeclared) > 0 {
		return clusterinfo.RedeclaredError(obj.Name, redeclared).Error(), nil
	}
	return "", nil
}

// foreignNacosEndpoint is the endpoint the template's nacos block names when it lies outside
// both the template's namespace and vela-system (ParseExpandedWriterConfig applies the
// vela-system default); nil without a block, and nil for an endpoint that is free to use.
func foreignNacosEndpoint(template cue.Value, namespace string) *writer.ConfigRef {
	cfg := writer.ParseExpandedWriterConfig(template)
	if cfg.Nacos == nil || cfg.Nacos.Endpoint.Name == "" {
		return nil
	}
	if endpoint := cfg.Nacos.Endpoint; !legacyconfig.EndpointNamespaceFree(namespace, endpoint.Namespace) {
		return &endpoint
	}
	return nil
}

// RegisterValidatingHandler registers ConfigTemplate validation to the webhook server.
func RegisterValidatingHandler(mgr manager.Manager) {
	server := mgr.GetWebhookServer()
	handler := &ValidatingHandler{
		Decoder: admission.NewDecoder(mgr.GetScheme()),
		Client:  mgr.GetClient(),
	}
	if userInfo := utils.GetUserInfoFromConfig(mgr.GetConfig()); userInfo != nil {
		handler.ControllerUser = userInfo.Username
	}
	server.Register("/validating-config-oam-dev-v1alpha1-configtemplates", &webhook.Admission{Handler: handler})
}
