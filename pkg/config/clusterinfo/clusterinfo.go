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

// Package clusterinfo reads the facts of the cluster vela-core runs on: the
// properties of the Config vela-system/cluster-info, made from the ConfigTemplate
// of the same name and at most one extension of it. Crate and addon conditions,
// definition templates and DefKit placement read them as context.clusterInfo.
package clusterinfo

import (
	"context"
	"encoding/json"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	configv1alpha1 "github.com/oam-dev/kubevela/apis/config.oam.dev/v1alpha1"
	"github.com/oam-dev/kubevela/apis/types"
)

const (
	// Name is the name of the cluster-info ConfigTemplate and of the one Config
	// read from it.
	Name = "cluster-info"
	// LabelExtends marks a ConfigTemplate in Namespace() that adds fields to the
	// template its value names. Only Name may be extended, and only once.
	LabelExtends = "config.oam.dev/extends"
	// ContextKey is the context field the facts are read as.
	ContextKey = "clusterInfo"
)

// Namespace is where the template, its extension and the Config live: the
// KubeVela system namespace.
func Namespace() string {
	return types.DefaultKubeVelaNS
}

// Is reports whether key names the cluster-info Config or ConfigTemplate, which
// share their name and namespace.
func Is(key client.ObjectKey) bool {
	return key.Namespace == Namespace() && key.Name == Name
}

// Read returns the properties of the cluster-info Config: empty when the Config,
// or the Config kind, does not exist, so a cluster that has not described itself
// reads as one with no facts. A nil cli, no cluster at all, reads the same.
func Read(ctx context.Context, cli client.Reader) (map[string]any, error) {
	if cli == nil {
		return map[string]any{}, nil
	}
	var cfg configv1alpha1.Config
	if err := cli.Get(ctx, client.ObjectKey{Namespace: Namespace(), Name: Name}, &cfg); err != nil {
		if apierrors.IsNotFound(err) || kindMissing(err) {
			return map[string]any{}, nil
		}
		return nil, fmt.Errorf("read config %s/%s: %w", Namespace(), Name, err)
	}
	return Properties(&cfg)
}

// Properties returns cfg's inline properties. The facts are read by every
// render, so they are not kept in a Secret: spec.propertiesFrom is refused.
func Properties(cfg *configv1alpha1.Config) (map[string]any, error) {
	if cfg.Spec.PropertiesFrom != nil {
		return nil, ErrPropertiesFrom
	}
	out := map[string]any{}
	if cfg.Spec.Properties != nil && len(cfg.Spec.Properties.Raw) > 0 {
		if err := json.Unmarshal(cfg.Spec.Properties.Raw, &out); err != nil {
			return nil, fmt.Errorf("decode spec.properties of config %s/%s: %w", Namespace(), Name, err)
		}
	}
	return out, nil
}

// ErrPropertiesFrom is the refusal of a cluster-info Config that keeps its
// properties in a Secret.
var ErrPropertiesFrom = fmt.Errorf("config %s must set spec.properties: its facts are read by every render, so spec.propertiesFrom is not supported", Name)

// Missing returns the fields of required that info does not set, in order.
func Missing(info map[string]any, required []string) []string {
	var out []string
	for _, f := range required {
		if v, ok := info[f]; !ok || v == nil {
			out = append(out, f)
		}
	}
	return out
}

// Extensions returns the ConfigTemplates in Namespace() labelled to extend Name.
// A cluster that does not serve the ConfigTemplate kind has none.
func Extensions(ctx context.Context, cli client.Reader) ([]configv1alpha1.ConfigTemplate, error) {
	var list configv1alpha1.ConfigTemplateList
	if err := cli.List(ctx, &list, client.InNamespace(Namespace()), client.MatchingLabels{LabelExtends: Name}); err != nil {
		if kindMissing(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("list extensions of config template %s/%s: %w", Namespace(), Name, err)
	}
	return list.Items, nil
}

// Extension returns the one extension of the cluster-info template, or nil when
// there is none. More than one is refused: admission allows one, so a second
// reached the cluster with the webhooks off.
func Extension(ctx context.Context, cli client.Reader) (*configv1alpha1.ConfigTemplate, error) {
	exts, err := Extensions(ctx, cli)
	if err != nil {
		return nil, err
	}
	switch len(exts) {
	case 0:
		return nil, nil
	case 1:
		return &exts[0], nil
	default:
		return nil, fmt.Errorf("config template %s/%s has %d extensions (%s and %s); only one ConfigTemplate may carry %s=%s",
			Namespace(), Name, len(exts), exts[0].Name, exts[1].Name, LabelExtends, Name)
	}
}

func kindMissing(err error) bool {
	return meta.IsNoMatchError(err) || runtime.IsNotRegisteredError(err)
}
