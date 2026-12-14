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

package clusterinfo

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	configv1alpha1 "github.com/oam-dev/kubevela/apis/config.oam.dev/v1alpha1"
	"github.com/oam-dev/kubevela/apis/core.oam.dev/common"
	"github.com/oam-dev/kubevela/apis/core.oam.dev/v1beta1"
	"github.com/oam-dev/kubevela/pkg/oam"
	velacommon "github.com/oam-dev/kubevela/pkg/utils/common"
)

func app(name, componentType string) *v1beta1.Application {
	return &v1beta1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "team-a"},
		Spec:       v1beta1.ApplicationSpec{Components: []common.ApplicationComponent{{Name: "c", Type: componentType}}},
	}
}

func facts(props string) *configv1alpha1.Config {
	return &configv1alpha1.Config{
		ObjectMeta: metav1.ObjectMeta{Name: "cluster-info", Namespace: "vela-system"},
		Spec:       configv1alpha1.ConfigSpec{Properties: &runtime.RawExtension{Raw: []byte(props)}},
	}
}

func restarted(t *testing.T, cli client.Client) []string {
	t.Helper()
	var apps v1beta1.ApplicationList
	require.NoError(t, cli.List(context.Background(), &apps))
	var out []string
	for _, a := range apps.Items {
		if a.Annotations[oam.AnnotationWorkflowRestart] == "true" {
			out = append(out, a.Name)
		}
	}
	return out
}

func clearRestarts(t *testing.T, cli client.Client) {
	t.Helper()
	var apps v1beta1.ApplicationList
	require.NoError(t, cli.List(context.Background(), &apps))
	for i := range apps.Items {
		a := &apps.Items[i]
		delete(a.Annotations, oam.AnnotationWorkflowRestart)
		require.NoError(t, cli.Update(context.Background(), a))
	}
}

func TestReconcileRestartsWhatReadsTheFacts(t *testing.T) {
	ctx := context.Background()
	req := ctrl.Request{NamespacedName: client.ObjectKey{Namespace: "vela-system", Name: "cluster-info"}}
	cli := fake.NewClientBuilder().WithScheme(velacommon.Scheme).
		WithObjects(facts(`{"provider":"aws"}`), app("crates", "crate"), app("addons", "addon"), app("web", "webservice")).Build()
	r := &Reconciler{Client: cli}

	_, err := r.Reconcile(ctx, req)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"crates", "addons"}, restarted(t, cli), "new facts restart the crate and addon Applications only")

	clearRestarts(t, cli)
	_, err = r.Reconcile(ctx, req)
	require.NoError(t, err)
	require.Empty(t, restarted(t, cli), "the same facts, as a controller restart replays them, restart nothing")

	var cfg configv1alpha1.Config
	require.NoError(t, cli.Get(ctx, req.NamespacedName, &cfg))
	cfg.Spec.Properties = &runtime.RawExtension{Raw: []byte(`{"provider":"gcp"}`)}
	require.NoError(t, cli.Update(ctx, &cfg))
	_, err = r.Reconcile(ctx, req)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"crates", "addons"}, restarted(t, cli), "changed facts restart them again")

	clearRestarts(t, cli)
	require.NoError(t, cli.Delete(ctx, &cfg))
	_, err = r.Reconcile(ctx, req)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"crates", "addons"}, restarted(t, cli), "facts deleted restart them too")
}

func TestDigestIgnoresKeyOrder(t *testing.T) {
	a, err := digestOf(map[string]any{"provider": "aws", "region": "us-east-1"})
	require.NoError(t, err)
	b, err := digestOf(map[string]any{"region": "us-east-1", "provider": "aws"})
	require.NoError(t, err)
	require.Equal(t, a, b)
}
