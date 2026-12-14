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

package addon

import (
	"context"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/oam-dev/kubevela/pkg/crate"
)

const cloudParams = `parameter: {
	bucket: *"logs" | string
}
`

const cloudDoc = `scenarios: {
	aws: {label: "On AWS", when: context.clusterInfo.provider == "aws", example: context: clusterInfo: provider: "aws"}
	gcp: {label: "On GCP", when: context.clusterInfo.provider == "gcp", example: context: clusterInfo: provider: "gcp"}
}
crates: kit: {
	lines: {
		v1: scenario: "aws"
		v2: scenario: "gcp"
	}
	parameters: {
		bucket: parameter.bucket
		region: context.clusterInfo.region
	}
}
`

func cloudPackage(t *testing.T, facts map[string]any) *InstallPackage {
	t.Helper()
	c, err := ParseConditions("cloud", cloudDoc, cloudParams)
	require.NoError(t, err)
	def := func(name string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte("apiVersion: core.oam.dev/v1beta1\nkind: ComponentDefinition\nmetadata:\n  name: " + name + "\n")}
	}
	kit, err := crate.ParseCrate(fstest.MapFS{
		"_crate.cue":            {Data: []byte("crate: \"kit\"\nversion: \"1.0.0\"\nparameter: {bucket: string, region?: string}\n")},
		"v1/_version.cue":       {Data: []byte("apiVersion: \"v1\"\n")},
		"v1/definitions/a.yaml": def("a"),
		"v2/_version.cue":       {Data: []byte("apiVersion: \"v2\"\n")},
		"v2/definitions/b.yaml": def("b"),
	})
	require.NoError(t, err)
	return &InstallPackage{
		Meta:         Meta{Name: "cloud", Version: "1.0.0", Conditions: c},
		Parameters:   cloudParams,
		ClusterInfo:  facts,
		InlineCrates: []*crate.Crate{kit},
	}
}

// Scenarios and crate parameters read the hub's facts as context.clusterInfo.
func TestPlanAddonReadsClusterInfo(t *testing.T) {
	plan, err := PlanAddon(context.Background(), cloudPackage(t, map[string]any{"provider": "aws", "region": "us-east-1"}), nil)
	require.NoError(t, err)
	assert.Equal(t, map[string]bool{"aws": true, "gcp": false}, plan.Scenarios)
	assert.Equal(t, map[string]bool{"v1": true, "v2": false}, plan.Crates["kit"].Lines)
	assert.Equal(t, map[string]any{"bucket": "logs", "region": "us-east-1"}, plan.Crates["kit"].Parameters)

	plan, err = PlanAddon(context.Background(), cloudPackage(t, nil), nil)
	require.NoError(t, err)
	assert.Equal(t, map[string]bool{"aws": false, "gcp": false}, plan.Scenarios, "a cluster without facts holds no scenario that reads them")
	assert.Equal(t, map[string]any{"bucket": "logs"}, plan.Crates["kit"].Parameters, "a parameter read from an unset fact is left out")
}

func TestParseConditionsReadsOnlyClusterInfoFromContext(t *testing.T) {
	for doc, want := range map[string]string{
		`scenarios: x: {label: "X", when: context.namespace == "a", example: parameter: bucket: "a"}`: "may read only context.clusterInfo",
		`scenarios: x: {label: "X", when: len(context) > 0, example: parameter: bucket: "a"}`:         "reads context as a whole",
		`scenarios: x: {label: "X", when: true, example: context: cluster: provider: "aws"}`:          `unknown field "cluster"`,
		`scenarios: x: {label: "X", when: true, example: context: clusterInfo: "aws"}`:                "example.context.clusterInfo must be a struct",
		`crates: kit: parameters: {region: context.addon.namespace}` + "\n" + `scenarios: {}`:         "may read only context.clusterInfo",
	} {
		_, err := ParseConditions("cloud", doc, cloudParams)
		require.Error(t, err, doc)
		assert.Contains(t, err.Error(), want, doc)
	}
}

func TestLintChecksAClusterInfoExample(t *testing.T) {
	c, err := ParseConditions("cloud", cloudDoc, cloudParams)
	require.NoError(t, err)
	assert.Empty(t, LintConditions(context.Background(), c))

	c, err = ParseConditions("cloud", `scenarios: aws: {label: "On AWS", when: context.clusterInfo.provider == "aws", example: context: clusterInfo: provider: "gcp"}`, cloudParams)
	require.NoError(t, err)
	findings := LintConditions(context.Background(), c)
	require.NotEmpty(t, findings)
	assert.Equal(t, "the scenario does not hold under its example", findings[0].Message)
}

// An addon's templates read the facts as context.clusterInfo.
func TestTemplateContextHasClusterInfo(t *testing.T) {
	out, err := addonCueTemplateRender{addon: cloudPackage(t, map[string]any{"provider": "aws"})}.formatContext()
	require.NoError(t, err)
	assert.Contains(t, out, `"clusterInfo":{"provider":"aws"}`)

	out, err = addonCueTemplateRender{addon: cloudPackage(t, nil)}.formatContext()
	require.NoError(t, err)
	assert.Contains(t, out, `"clusterInfo":{}`)
}
