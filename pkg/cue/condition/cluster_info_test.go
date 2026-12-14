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

package condition

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var contextScope = Scope{Roots: []string{RootParameter, RootContext}}

func decode(t *testing.T, s string) map[string]any {
	t.Helper()
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(s), &out))
	return out
}

// A cluster may not describe itself: a term reading a fact it does not set is
// false, as one reading an unset parameter is.
func TestAnUnsetClusterInfoFactIsFalse(t *testing.T) {
	for src, cases := range map[string]map[string]bool{
		`context.clusterInfo.provider == "aws"`: {
			`{"clusterInfo": {"provider": "aws"}}`: true,
			`{"clusterInfo": {"provider": "gcp"}}`: false,
			`{"clusterInfo": {}}`:                  false,
			`{}`:                                   false,
		},
		`context.clusterInfo.provider != "aws" || context.namespace == "x"`: {
			`{"namespace": "x", "clusterInfo": {}}`: true,
			`{"namespace": "y", "clusterInfo": {}}`: false,
		},
	} {
		e, err := ParseExpression("x", src, contextScope)
		require.NoError(t, err)
		for ctx, want := range cases {
			got, err := e.Eval(context.Background(), Inputs{Context: decode(t, ctx)})
			require.NoError(t, err, src+" over "+ctx)
			assert.Equal(t, want, got, src+" over "+ctx)
		}
	}
}

func TestFileReadsClusterInfo(t *testing.T) {
	for src, want := range map[string]bool{
		`enabled: context.clusterInfo.provider == "aws"`:                                 true,
		`enabled: context["clusterInfo"].region != ""`:                                   true,
		`enabled: len(context) > 0`:                                                      true,
		`enabled: context.namespace == "x" && parameter.on == true`:                      false,
		`enabled: parameter.on`:                                                          false,
		"context: required: [\"provider\"]\nenabled: true || context.namespace == \"x\"": false,
	} {
		f, err := ParseFile("f.cue", src, "enabled", contextScope)
		require.NoError(t, err, src)
		assert.Equal(t, want, f.ReadsClusterInfo(), src)
	}

	f, err := ParseFile("f.cue", "context: required: [\"provider\"]\nenabled: context.clusterInfo.provider == \"aws\"", "enabled", contextScope)
	require.NoError(t, err)
	got, present, err := f.Eval(context.Background(), Inputs{Context: map[string]any{"clusterInfo": map[string]any{"provider": "aws"}}}, nil)
	require.NoError(t, err)
	assert.True(t, present)
	assert.True(t, got, "a context block in the file unifies with the context given")
}
