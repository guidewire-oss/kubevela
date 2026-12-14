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

// Package clusterinfo re-renders what reads the hub's facts when the
// cluster-info Config changes: the Applications that install crates or addons,
// whose conditions decide what installs from context.clusterInfo.
package clusterinfo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	configv1alpha1 "github.com/oam-dev/kubevela/apis/config.oam.dev/v1alpha1"
	"github.com/oam-dev/kubevela/apis/core.oam.dev/v1beta1"
	"github.com/oam-dev/kubevela/pkg/config/clusterinfo"
	oamctrl "github.com/oam-dev/kubevela/pkg/controller/core.oam.dev"
	"github.com/oam-dev/kubevela/pkg/oam"
)

// AnnotationRenderedHash records, on the cluster-info Config, a digest of the
// properties the Applications reading them were last restarted for, so a
// controller restart, which replays every Config, restarts nothing.
const AnnotationRenderedHash = "config.oam.dev/cluster-info-rendered"

// The component types whose render decides what installs from the hub's facts.
const (
	componentCrate = "crate"
	componentAddon = "addon"
)

// Reconciler restarts the workflows of the Applications with a crate or addon
// component when the cluster-info Config's properties change, so their crates
// and addons are decided again against the new facts. A definition that reads
// context.clusterInfo picks the facts up on its Application's next run.
type Reconciler struct {
	client.Client
}

// Reconcile compares the Config's properties with those last acted on and
// restarts the Applications that read them when they differ.
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var cfg configv1alpha1.Config
	if err := r.Get(ctx, req.NamespacedName, &cfg); err != nil {
		if !apierrors.IsNotFound(err) {
			return ctrl.Result{}, err
		}
		// Deleted: the hub has no facts now. Only the delete event comes here,
		// so this runs once.
		return ctrl.Result{}, r.restart(ctx)
	}
	if cfg.DeletionTimestamp != nil {
		return ctrl.Result{}, nil
	}
	props, err := clusterinfo.Properties(&cfg)
	if err != nil {
		klog.ErrorS(err, "Not restarting the Applications that read the cluster's facts", "config", klog.KObj(&cfg))
		return ctrl.Result{}, nil
	}
	digest, err := digestOf(props)
	if err != nil {
		return ctrl.Result{}, err
	}
	if cfg.Annotations[AnnotationRenderedHash] == digest {
		return ctrl.Result{}, nil
	}
	if err := r.restart(ctx); err != nil {
		return ctrl.Result{}, err
	}
	patch := client.MergeFrom(cfg.DeepCopy())
	metav1.SetMetaDataAnnotation(&cfg.ObjectMeta, AnnotationRenderedHash, digest)
	return ctrl.Result{}, r.Patch(ctx, &cfg, patch)
}

// restart sets app.oam.dev/restart-workflow on every Application with a crate
// or addon component, which runs its workflow again.
func (r *Reconciler) restart(ctx context.Context) error {
	var apps v1beta1.ApplicationList
	if err := r.List(ctx, &apps); err != nil {
		return fmt.Errorf("list Applications to restart for the cluster's facts: %w", err)
	}
	for i := range apps.Items {
		app := &apps.Items[i]
		if app.DeletionTimestamp != nil || !readsClusterInfo(app) {
			continue
		}
		patch := client.MergeFrom(app.DeepCopy())
		metav1.SetMetaDataAnnotation(&app.ObjectMeta, oam.AnnotationWorkflowRestart, "true")
		if err := r.Patch(ctx, app, patch); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("restart Application %s/%s for the cluster's facts: %w", app.Namespace, app.Name, err)
		}
		klog.InfoS("Restarting the workflow for the cluster's facts", "application", klog.KObj(app))
	}
	return nil
}

// readsClusterInfo reports whether app installs a crate or an addon.
func readsClusterInfo(app *v1beta1.Application) bool {
	for _, c := range app.Spec.Components {
		if c.Type == componentCrate || c.Type == componentAddon {
			return true
		}
	}
	return false
}

// digestOf is a digest of props; json.Marshal sorts map keys, so equal
// properties digest alike.
func digestOf(props map[string]any) (string, error) {
	b, err := json.Marshal(props)
	if err != nil {
		return "", fmt.Errorf("digest the cluster's facts: %w", err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// SetupWithManager watches the cluster-info Config only.
func (r *Reconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		Named("cluster-info").
		For(&configv1alpha1.Config{}, builder.WithPredicates(predicate.NewPredicateFuncs(func(obj client.Object) bool {
			return clusterinfo.Is(client.ObjectKeyFromObject(obj))
		}))).
		Complete(r)
}

// Setup adds the controller that restarts Applications when the cluster's
// facts change.
func Setup(mgr ctrl.Manager, _ oamctrl.Args) error {
	return (&Reconciler{Client: mgr.GetClient()}).SetupWithManager(mgr)
}
