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
	"fmt"
	"sort"
	"strings"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/oam-dev/kubevela/pkg/config/clusterinfo"
)

// ClusterLabels returns the labels placement matches against: the cluster's
// facts, the properties of the cluster-info Config in vela-system, as strings.
// A fact that is a struct or a list is not a label and is left out.
//
// Returns an empty map (not an error) when the cluster has no cluster-info
// Config, so definitions without placement constraints work on any cluster.
func ClusterLabels(ctx context.Context, c client.Reader) (map[string]string, error) {
	facts, err := clusterinfo.Read(ctx, c)
	if err != nil {
		return nil, err
	}
	labels := make(map[string]string, len(facts))
	for k, v := range facts {
		switch v.(type) {
		case string, bool, float64, int, int64:
			labels[k] = fmt.Sprint(v)
		}
	}
	return labels, nil
}

// FormatClusterLabels returns a formatted string representation of cluster labels
// suitable for display in CLI output.
func FormatClusterLabels(labels map[string]string) string {
	if len(labels) == 0 {
		return "(no labels)"
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, k+"="+labels[k])
	}
	return strings.Join(pairs, ", ")
}
