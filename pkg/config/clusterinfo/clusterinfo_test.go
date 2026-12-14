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
	"os"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	configv1alpha1 "github.com/oam-dev/kubevela/apis/config.oam.dev/v1alpha1"
	"github.com/oam-dev/kubevela/pkg/utils/common"
)

func config(props string) *configv1alpha1.Config {
	return &configv1alpha1.Config{
		ObjectMeta: metav1.ObjectMeta{Name: Name, Namespace: Namespace()},
		Spec: configv1alpha1.ConfigSpec{
			TemplateRef: &configv1alpha1.ConfigTemplateReference{Name: Name},
			Properties:  &runtime.RawExtension{Raw: []byte(props)},
		},
	}
}

func TestRead(t *testing.T) {
	ctx := context.Background()

	t.Run("no config reads as no facts", func(t *testing.T) {
		cli := fake.NewClientBuilder().WithScheme(common.Scheme).Build()
		got, err := Read(ctx, cli)
		require.NoError(t, err)
		require.Equal(t, map[string]any{}, got)
	})

	t.Run("no config kind reads as no facts", func(t *testing.T) {
		cli := fake.NewClientBuilder().WithScheme(runtime.NewScheme()).Build()
		got, err := Read(ctx, cli)
		require.NoError(t, err)
		require.Equal(t, map[string]any{}, got)
	})

	t.Run("inline properties", func(t *testing.T) {
		cli := fake.NewClientBuilder().WithScheme(common.Scheme).WithObjects(config(`{"provider":"aws","region":"us-east-1","galaxy":"prod"}`)).Build()
		got, err := Read(ctx, cli)
		require.NoError(t, err)
		require.Equal(t, map[string]any{"provider": "aws", "region": "us-east-1", "galaxy": "prod"}, got)
	})

	t.Run("a config of another name is not read", func(t *testing.T) {
		other := config(`{"provider":"aws"}`)
		other.Name = "cluster-info-2"
		cli := fake.NewClientBuilder().WithScheme(common.Scheme).WithObjects(other).Build()
		got, err := Read(ctx, cli)
		require.NoError(t, err)
		require.Equal(t, map[string]any{}, got)
	})

	t.Run("properties from a secret are refused", func(t *testing.T) {
		cfg := config("")
		cfg.Spec.Properties = nil
		cfg.Spec.PropertiesFrom = &configv1alpha1.PropertiesReference{SecretRef: configv1alpha1.SecretKeySelector{Name: "facts"}}
		cli := fake.NewClientBuilder().WithScheme(common.Scheme).WithObjects(cfg).Build()
		_, err := Read(ctx, cli)
		require.ErrorIs(t, err, ErrPropertiesFrom)
	})
}

func TestIs(t *testing.T) {
	require.True(t, Is(client.ObjectKey{Namespace: "vela-system", Name: "cluster-info"}))
	require.False(t, Is(client.ObjectKey{Namespace: "default", Name: "cluster-info"}))
	require.False(t, Is(client.ObjectKey{Namespace: "vela-system", Name: "other"}))
}

func TestMissing(t *testing.T) {
	info := map[string]any{"provider": "aws", "region": nil}
	require.Equal(t, []string{"region", "accountId"}, Missing(info, []string{"provider", "region", "accountId"}))
	require.Empty(t, Missing(info, []string{"provider"}))
	require.Empty(t, Missing(info, nil))
}

func extension(name string) *configv1alpha1.ConfigTemplate {
	return &configv1alpha1.ConfigTemplate{ObjectMeta: metav1.ObjectMeta{
		Name: name, Namespace: Namespace(), Labels: map[string]string{LabelExtends: Name},
	}}
}

func TestExtension(t *testing.T) {
	ctx := context.Background()
	unlabelled := &configv1alpha1.ConfigTemplate{ObjectMeta: metav1.ObjectMeta{Name: "plain", Namespace: Namespace()}}
	elsewhere := extension("elsewhere")
	elsewhere.Namespace = "default"

	cli := fake.NewClientBuilder().WithScheme(common.Scheme).WithObjects(unlabelled, elsewhere).Build()
	got, err := Extension(ctx, cli)
	require.NoError(t, err)
	require.Nil(t, got)

	cli = fake.NewClientBuilder().WithScheme(common.Scheme).WithObjects(unlabelled, extension("galaxy")).Build()
	got, err = Extension(ctx, cli)
	require.NoError(t, err)
	require.Equal(t, "galaxy", got.Name)

	cli = fake.NewClientBuilder().WithScheme(common.Scheme).WithObjects(extension("a"), extension("b")).Build()
	_, err = Extension(ctx, cli)
	require.ErrorContains(t, err, "has 2 extensions")

	cli = fake.NewClientBuilder().WithScheme(runtime.NewScheme()).Build()
	got, err = Extension(ctx, cli)
	require.NoError(t, err)
	require.Nil(t, got)
}

func baseTemplate(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../../charts/vela-core/config-templates/cluster-info.cue")
	require.NoError(t, err)
	return string(b)
}

func parameterOf(t *testing.T, src string) cue.Value {
	t.Helper()
	v := cuecontext.New().CompileString(src)
	require.NoError(t, v.Err())
	return v.LookupPath(cue.ParsePath("template.parameter"))
}

// validate is what the Config webhook does with the combined template: fill the
// properties into template.parameter and validate.
func validate(t *testing.T, combined, props string) error {
	t.Helper()
	ctx := cuecontext.New()
	v := ctx.CompileString(combined)
	require.NoError(t, v.Err(), combined)
	param := v.LookupPath(cue.ParsePath("template.parameter"))
	filled := param.Unify(ctx.CompileString(props))
	if err := filled.Err(); err != nil {
		return err
	}
	return filled.Validate(cue.Concrete(true))
}

func TestCombine(t *testing.T) {
	base := baseTemplate(t)
	baseParam := parameterOf(t, base)
	valid := `{clusterName: "prod-east", provider: "aws", region: "us-east-1"}`

	t.Run("the base alone is closed to its own fields", func(t *testing.T) {
		combined, err := Combine(base, baseParam, cue.Value{}, "")
		require.NoError(t, err)
		require.NoError(t, validate(t, combined, valid))
		require.NoError(t, validate(t, combined, `{clusterName: "c", provider: "aws", region: "r", accountId: "123"}`))
		require.Error(t, validate(t, combined, `{clusterName: "c", provider: "aws", region: "r", galaxy: "prod"}`))
		require.Error(t, validate(t, combined, `{provider: "aws", region: "r"}`), "clusterName is required")
	})

	t.Run("an extension adds its fields and nothing else", func(t *testing.T) {
		ext := parameterOf(t, `
#Galaxy: "alpha" | "beta" | "prod"
template: parameter: {
	galaxy: #Galaxy
	tier?:  int
}`)
		combined, err := Combine(base, baseParam, ext, "galaxy")
		require.NoError(t, err)
		require.NoError(t, validate(t, combined, `{clusterName: "c", provider: "aws", region: "r", galaxy: "prod"}`))
		require.NoError(t, validate(t, combined, `{clusterName: "c", provider: "aws", region: "r", galaxy: "beta", tier: 2}`))
		require.Error(t, validate(t, combined, `{clusterName: "c", provider: "aws", region: "r", galaxy: "gamma"}`), "galaxy outside the enum")
		require.Error(t, validate(t, combined, valid), "galaxy is required by the extension")
		require.Error(t, validate(t, combined, `{clusterName: "c", provider: "aws", region: "r", galaxy: "prod", galxy: "prod"}`), "typo refused")
	})

	t.Run("an extension's imports are kept", func(t *testing.T) {
		ext := parameterOf(t, `
import "strings"
template: parameter: galaxy: string & strings.MinRunes(3)
`)
		combined, err := Combine(base, baseParam, ext, "galaxy")
		require.NoError(t, err)
		require.NoError(t, validate(t, combined, `{clusterName: "c", provider: "aws", region: "r", galaxy: "prod"}`))
		require.Error(t, validate(t, combined, `{clusterName: "c", provider: "aws", region: "r", galaxy: "p"}`))
	})

	t.Run("an extension that redeclares a base field is refused", func(t *testing.T) {
		ext := parameterOf(t, `template: parameter: {galaxy: string, provider: "aws", region: string}`)
		_, err := Combine(base, baseParam, ext, "galaxy")
		require.EqualError(t, err, "config template vela-system/galaxy extends vela-system/cluster-info and may only add fields; it redeclares provider, region, which the base declares")
	})
}

func TestRedeclared(t *testing.T) {
	baseParam := parameterOf(t, baseTemplate(t))
	got, err := Redeclared(baseParam, parameterOf(t, `template: parameter: {galaxy: string, accountId?: string}`))
	require.NoError(t, err)
	require.Equal(t, []string{"accountId"}, got)

	got, err = Redeclared(baseParam, parameterOf(t, `template: parameter: {galaxy: string}`))
	require.NoError(t, err)
	require.Empty(t, got)
}
