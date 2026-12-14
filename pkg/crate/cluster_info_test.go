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

package crate

import (
	"context"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// cloudFS is a crate whose aws line installs only on an AWS cluster and whose
// base line installs everywhere.
func cloudFS(crateExtra string) fstest.MapFS {
	def := func(name string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte("apiVersion: core.oam.dev/v1beta1\nkind: ComponentDefinition\nmetadata:\n  name: " + name + "\n")}
	}
	return fstest.MapFS{
		"_crate.cue":                 {Data: []byte("crate: \"cloud\"\nversion: \"1.0.0\"\n" + crateExtra)},
		"v1/_version.cue":            {Data: []byte("apiVersion: \"v1\"\n")},
		"v1/definitions/base.yaml":   def("base"),
		"v2/_version.cue":            {Data: []byte("apiVersion: \"v2\"\nenabled: context.clusterInfo.provider == \"aws\"\n")},
		"v2/definitions/s3.yaml":     def("s3"),
		"v3/_version.cue":            {Data: []byte("apiVersion: \"v3\"\nenabled: context.clusterInfo.provider == \"gcp\" || context.namespace == \"gcp-system\"\n")},
		"v3/definitions/bucket.yaml": def("bucket"),
	}
}

func TestDecideReadsClusterInfo(t *testing.T) {
	ctx := context.Background()
	cases := map[string]struct {
		crateExtra string
		install    Install
		want       []string
		wantErr    string
	}{
		"an aws cluster installs the aws line": {
			install: Install{ClusterInfo: map[string]any{"provider": "aws"}}, want: []string{"v1", "v2"},
		},
		"a gcp cluster installs the gcp line": {
			install: Install{ClusterInfo: map[string]any{"provider": "gcp"}}, want: []string{"v1", "v3"},
		},
		"a cluster without facts reads every fact as unset, so its terms are false": {
			install: Install{}, want: []string{"v1"},
		},
		"an unset fact falsifies its term only": {
			install: Install{Namespace: "gcp-system"}, want: []string{"v1", "v3"},
		},
		"a crate-level condition reads the facts": {
			crateExtra: "enabled: context.clusterInfo.region == \"eu-west-1\"\n",
			install:    Install{ClusterInfo: map[string]any{"provider": "aws", "region": "us-east-1"}}, want: nil,
		},
		"required facts that are set": {
			crateExtra: "context: required: [\"provider\", \"region\"]\n",
			install:    Install{ClusterInfo: map[string]any{"provider": "aws", "region": "us-east-1"}}, want: []string{"v1", "v2"},
		},
		"required facts that are not set": {
			crateExtra: "context: required: [\"provider\", \"accountId\", \"region\"]\n",
			install:    Install{ClusterInfo: map[string]any{"provider": "aws"}},
			wantErr:    "crate cloud requires context fields [accountId region] but they are not set",
		},
		"required facts and a condition in the same file": {
			crateExtra: "context: required: [\"provider\"]\nenabled: context.clusterInfo.provider != \"azure\"\n",
			install:    Install{ClusterInfo: map[string]any{"provider": "aws"}}, want: []string{"v1", "v2"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			parsed, err := ParseCrate(cloudFS(tc.crateExtra))
			require.NoError(t, err)
			decided, err := Decide(ctx, parsed, tc.install, nil)
			if tc.wantErr != "" {
				require.EqualError(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, enabledLineNames(decided))
		})
	}
}

func TestParseRequiredContext(t *testing.T) {
	parsed, err := ParseCrate(cloudFS("context: required: [\"provider\", \"accountId\"]\n"))
	require.NoError(t, err)
	assert.Equal(t, []string{"provider", "accountId"}, parsed.RequiredContext)

	parsed, err = ParseCrate(cloudFS(""))
	require.NoError(t, err)
	assert.Nil(t, parsed.RequiredContext)

	for extra, want := range map[string]string{
		"context: required: [\"provider\", \"provider\"]\n": "context.required lists provider twice",
		"context: required: [\"\"]\n":                       "context.required[0] is empty",
		"context: optional: [\"provider\"]\n":               "context takes required, a list of context.clusterInfo fields",
		"context: required: \"provider\"\n":                 "context takes required, a list of context.clusterInfo fields",
	} {
		_, err := ParseCrate(cloudFS(extra))
		require.Error(t, err, extra)
		assert.Contains(t, err.Error(), want, extra)
	}
}

func TestReadsClusterInfo(t *testing.T) {
	plain := fstest.MapFS{
		"_crate.cue":            {Data: []byte("crate: \"plain\"\nversion: \"1.0.0\"\nenabled: context.namespace != \"kube-system\"\n")},
		"v1/_version.cue":       {Data: []byte("apiVersion: \"v1\"\nenabled: context.cluster.kubernetesVersion.minor >= 30\n")},
		"v1/definitions/a.yaml": {Data: []byte("apiVersion: core.oam.dev/v1beta1\nkind: ComponentDefinition\nmetadata:\n  name: a\n")},
	}
	parsed, err := ParseCrate(plain)
	require.NoError(t, err)
	assert.False(t, parsed.ReadsClusterInfo(), "reads other context only")

	parsed, err = ParseCrate(cloudFS(""))
	require.NoError(t, err)
	assert.True(t, parsed.ReadsClusterInfo(), "a line condition reads it")

	required := cloudFS("context: required: [\"provider\"]\n")
	required["v2/_version.cue"] = &fstest.MapFile{Data: []byte("apiVersion: \"v2\"\n")}
	required["v3/_version.cue"] = &fstest.MapFile{Data: []byte("apiVersion: \"v3\"\n")}
	parsed, err = ParseCrate(required)
	require.NoError(t, err)
	assert.True(t, parsed.ReadsClusterInfo(), "context.required needs it")
}
