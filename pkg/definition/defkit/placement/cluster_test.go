/*
Copyright 2025 The KubeVela Authors.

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

package placement

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	configv1alpha1 "github.com/oam-dev/kubevela/apis/config.oam.dev/v1alpha1"
	"github.com/oam-dev/kubevela/pkg/utils/common"
)

func clusterInfo(props string) *configv1alpha1.Config {
	return &configv1alpha1.Config{
		ObjectMeta: metav1.ObjectMeta{Name: "cluster-info", Namespace: "vela-system"},
		Spec:       configv1alpha1.ConfigSpec{Properties: &runtime.RawExtension{Raw: []byte(props)}},
	}
}

func TestClusterLabels(t *testing.T) {
	tests := []struct {
		name     string
		objs     []client.Object
		expected map[string]string
	}{
		{
			name: "the cluster's facts, as strings",
			objs: []client.Object{clusterInfo(`{"provider":"aws","region":"us-east-1","gpu":true,"zones":3}`)},
			expected: map[string]string{
				"provider": "aws",
				"region":   "us-east-1",
				"gpu":      "true",
				"zones":    "3",
			},
		},
		{
			name:     "a fact that is a struct or a list is not a label",
			objs:     []client.Object{clusterInfo(`{"provider":"aws","tags":{"team":"a"},"zones":["a","b"]}`)},
			expected: map[string]string{"provider": "aws"},
		},
		{
			name:     "no cluster-info Config",
			expected: map[string]string{},
		},
		{
			name: "the retired ConfigMap is not read",
			objs: []client.Object{&corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: "vela-cluster-identity", Namespace: "vela-system"},
				Data:       map[string]string{"provider": "aws"},
			}},
			expected: map[string]string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cli := fake.NewClientBuilder().WithScheme(common.Scheme).WithObjects(tt.objs...).Build()
			labels, err := ClusterLabels(context.Background(), cli)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, labels)
		})
	}
}

func TestFormatClusterLabels(t *testing.T) {
	assert.Equal(t, "(no labels)", FormatClusterLabels(map[string]string{}))
	assert.Equal(t, "(no labels)", FormatClusterLabels(nil))
	assert.Equal(t, "provider=aws", FormatClusterLabels(map[string]string{"provider": "aws"}))
	assert.Equal(t, "environment=production, provider=aws", FormatClusterLabels(map[string]string{"provider": "aws", "environment": "production"}))
}
