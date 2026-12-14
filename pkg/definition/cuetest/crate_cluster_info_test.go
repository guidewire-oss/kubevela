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

package cuetest

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The documented example installs the line for the cluster's provider, and
// refuses a cluster that does not set the facts it requires.
func TestCrateClusterInfoExample(t *testing.T) {
	const dir = "../../../docs/examples/crate-cluster-info/cloud-storage"

	aws, err := RenderCrate(dir, CrateInput{Facts: &AddonFacts{ClusterInfo: map[string]any{"provider": "aws", "region": "us-east-1"}}})
	require.NoError(t, err)
	require.Equal(t, map[string]bool{"v1": true, "v2": false}, aws.Lines)

	gcp, err := RenderCrate(dir, CrateInput{Facts: &AddonFacts{ClusterInfo: map[string]any{"provider": "gcp", "region": "europe-west1"}}})
	require.NoError(t, err)
	require.Equal(t, map[string]bool{"v1": false, "v2": true}, gcp.Lines)

	_, err = RenderCrate(dir, CrateInput{Facts: &AddonFacts{ClusterInfo: map[string]any{"provider": "aws"}}})
	require.EqualError(t, err, "crate cloud-storage requires context fields [region] but they are not set")
}
