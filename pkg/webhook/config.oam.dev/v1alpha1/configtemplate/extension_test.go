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
	"testing"

	"github.com/stretchr/testify/assert"
	admissionv1 "k8s.io/api/admission/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	configv1alpha1 "github.com/oam-dev/kubevela/apis/config.oam.dev/v1alpha1"
	"github.com/oam-dev/kubevela/pkg/config/clusterinfo"
)

const clusterInfoBase = `
template: parameter: {
	clusterName: string
	provider:    string
	region:      string
	accountId?:  string
}
`

func extensionOf(name, namespace, target, cue string) *configv1alpha1.ConfigTemplate {
	ct := templateIn(name, namespace, configv1alpha1.ConfigTemplateScopeSystem, cue)
	ct.Labels = map[string]string{clusterinfo.LabelExtends: target}
	return ct
}

func handlerWith(objs ...client.Object) *ValidatingHandler {
	return &ValidatingHandler{
		Decoder: admission.NewDecoder(k8sscheme.Scheme),
		Client:  fake.NewClientBuilder().WithScheme(k8sscheme.Scheme).WithObjects(objs...).Build(),
	}
}

func TestHandle_ClusterInfoExtension(t *testing.T) {
	gvr := metav1.GroupVersionResource(configTemplateGVR)
	base := templateIn(clusterinfo.Name, "vela-system", configv1alpha1.ConfigTemplateScopeSystem, clusterInfoBase)
	galaxy := `template: parameter: galaxy: "alpha" | "beta" | "prod"`

	cases := []struct {
		name    string
		objs    []client.Object
		obj     *configv1alpha1.ConfigTemplate
		op      admissionv1.Operation
		allowed bool
		message string
	}{{
		name:    "one extension that only adds fields",
		objs:    []client.Object{base},
		obj:     extensionOf("galaxy", "vela-system", clusterinfo.Name, galaxy),
		allowed: true,
	}, {
		name:    "an extension admitted before the base is installed",
		obj:     extensionOf("galaxy", "vela-system", clusterinfo.Name, galaxy),
		allowed: true,
	}, {
		name:    "redeclaring base fields",
		objs:    []client.Object{base},
		obj:     extensionOf("galaxy", "vela-system", clusterinfo.Name, `template: parameter: {galaxy: string, provider: "aws", accountId?: string}`),
		message: "config template vela-system/galaxy extends vela-system/cluster-info and may only add fields; it redeclares accountId, provider, which the base declares",
	}, {
		name:    "a second extension",
		objs:    []client.Object{base, extensionOf("galaxy", "vela-system", clusterinfo.Name, galaxy)},
		obj:     extensionOf("tier", "vela-system", clusterinfo.Name, `template: parameter: tier: int`),
		message: "config template vela-system/tier: vela-system/galaxy already extends vela-system/cluster-info, and only one template may",
	}, {
		name:    "updating the one extension",
		objs:    []client.Object{base, extensionOf("galaxy", "vela-system", clusterinfo.Name, galaxy)},
		obj:     extensionOf("galaxy", "vela-system", clusterinfo.Name, `template: parameter: galaxy: string`),
		op:      admissionv1.Update,
		allowed: true,
	}, {
		name:    "extending another template",
		obj:     extensionOf("galaxy", "vela-system", "other", galaxy),
		message: "config template vela-system/galaxy: config.oam.dev/extends=other names a template that cannot be extended; only cluster-info can",
	}, {
		name:    "an extension outside vela-system",
		obj:     extensionOf("galaxy", "team-a", clusterinfo.Name, galaxy),
		message: "config template team-a/galaxy: an extension of cluster-info lives in vela-system, beside it",
	}, {
		name:    "the base extending itself",
		obj:     extensionOf(clusterinfo.Name, "vela-system", clusterinfo.Name, clusterInfoBase),
		message: "config template vela-system/cluster-info cannot extend itself",
	}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			op := tc.op
			if op == "" {
				op = admissionv1.Create
			}
			if op == admissionv1.Create && tc.obj.Namespace != "vela-system" {
				tc.obj.Spec.Scope = configv1alpha1.ConfigTemplateScopeNamespace
			}
			resp := handlerWith(tc.objs...).Handle(context.TODO(), newRequest(t, op, gvr, tc.obj))
			assert.Equal(t, tc.allowed, resp.Allowed, resp.Result.Message)
			if tc.message != "" {
				assert.Equal(t, tc.message, resp.Result.Message)
			}
		})
	}
}
