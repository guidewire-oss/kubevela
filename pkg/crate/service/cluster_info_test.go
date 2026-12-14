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

package service

import (
	"context"
	"errors"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/oam-dev/kubevela/pkg/crate"
	"github.com/oam-dev/kubevela/pkg/crate/service/api"
)

func providerCrate(t *testing.T) *crate.Crate {
	t.Helper()
	def := func(name string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte("apiVersion: core.oam.dev/v1beta1\nkind: ComponentDefinition\nmetadata:\n  name: " + name + "\n")}
	}
	c, err := crate.ParseCrate(fstest.MapFS{
		"_crate.cue":              {Data: []byte("crate: \"cloud\"\nversion: \"1.0.0\"\n")},
		"v1/_version.cue":         {Data: []byte("apiVersion: \"v1\"\nenabled: context.clusterInfo.provider == \"aws\"\n")},
		"v1/definitions/s3.yaml":  def("s3"),
		"v2/_version.cue":         {Data: []byte("apiVersion: \"v2\"\nenabled: context.clusterInfo.provider == \"gcp\"\n")},
		"v2/definitions/gcs.yaml": def("gcs"),
	})
	require.NoError(t, err)
	return c
}

// The renderer reads the cluster-info Config for a crate that reads
// context.clusterInfo, and only for one.
func TestRenderCrateReadsClusterInfo(t *testing.T) {
	reads := 0
	facts := map[string]any{"provider": "aws"}
	r := &rendererImpl{clusterFn: hubCluster, fetchFn: cdFetch(providerCrate(t)),
		clusterInfoFn: func(context.Context) (map[string]any, error) {
			reads++
			return facts, nil
		}}
	res, err := r.RenderCrate(context.Background(), api.CrateRequest{Crate: "cloud", Version: "1.0.0"})
	require.NoError(t, err)
	assert.Equal(t, 1, reads)
	assert.Contains(t, componentNames(t, res.Application), "cloud-v1-defs")
	assert.NotContains(t, componentNames(t, res.Application), "cloud-v2-defs")

	facts = map[string]any{"provider": "gcp"}
	res, err = r.RenderCrate(context.Background(), api.CrateRequest{Crate: "cloud", Version: "1.0.0"})
	require.NoError(t, err)
	assert.Contains(t, componentNames(t, res.Application), "cloud-v2-defs")
	assert.NotContains(t, componentNames(t, res.Application), "cloud-v1-defs")

	boom := errors.New("apiserver down")
	r.clusterInfoFn = func(context.Context) (map[string]any, error) { return nil, boom }
	_, err = r.RenderCrate(context.Background(), api.CrateRequest{Crate: "cloud", Version: "1.0.0"})
	require.ErrorIs(t, err, boom)

	reads = 0
	plain := &rendererImpl{clusterFn: hubCluster, fetchFn: cdFetch(fixtureCrate()),
		clusterInfoFn: func(context.Context) (map[string]any, error) {
			reads++
			return nil, nil
		}}
	_, err = plain.RenderCrate(context.Background(), api.CrateRequest{Crate: "s3", Version: "1.0.0"})
	require.NoError(t, err)
	assert.Zero(t, reads, "a crate that does not read context.clusterInfo does not read the Config")
}
