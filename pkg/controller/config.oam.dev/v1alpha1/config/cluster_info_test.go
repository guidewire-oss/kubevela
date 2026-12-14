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

package config

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	configv1alpha1 "github.com/oam-dev/kubevela/apis/config.oam.dev/v1alpha1"
	"github.com/oam-dev/kubevela/pkg/config/clusterinfo"
)

// A change to the extension changes the schema the cluster-info Config is checked
// against, so the Config is reconciled again.
func TestFindConfigsForTemplate_ClusterInfoExtension(t *testing.T) {
	r := &Reconciler{Client: fake.NewClientBuilder().WithScheme(k8sscheme.Scheme).Build()}
	ext := &configv1alpha1.ConfigTemplate{ObjectMeta: metav1.ObjectMeta{
		Name: "galaxy", Namespace: "vela-system", Labels: map[string]string{clusterinfo.LabelExtends: clusterinfo.Name},
	}}
	got := r.findConfigsForTemplate(context.TODO(), ext)
	require.Equal(t, []reconcile.Request{{NamespacedName: client.ObjectKey{Namespace: "vela-system", Name: "cluster-info"}}}, got)
}
