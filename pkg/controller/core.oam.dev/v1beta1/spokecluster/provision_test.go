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

package spokecluster

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/oam-dev/kubevela/apis/core.oam.dev/v1beta1"
	"github.com/oam-dev/kubevela/pkg/multicluster"
)

// provisioningPlane is a ClusterPlane with the given components, in the gateway namespace.
func provisioningPlane(name string, comps ...v1beta1.ClusterPlaneComponent) *v1beta1.ClusterPlane {
	return &v1beta1.ClusterPlane{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: multicluster.ClusterGatewaySecretNamespace},
		Spec:       v1beta1.ClusterPlaneSpec{Components: comps},
	}
}

func planeComponent(name, typ string, deps ...string) v1beta1.ClusterPlaneComponent {
	return v1beta1.ClusterPlaneComponent{
		Name: name, Type: typ,
		Properties: &runtime.RawExtension{Raw: []byte(`{}`)},
		DependsOn:  deps,
	}
}

// provisionSpoke is a provision-mode SpokeCluster naming the blueprint.
func provisionSpoke(blueprint string) *v1beta1.SpokeCluster {
	sc := spoke("cpspoke1", v1beta1.SpokeDeletionPolicyDetach)
	sc.Spec.Mode = v1beta1.SpokeClusterModeProvision
	sc.Spec.BlueprintRef = &v1beta1.BlueprintReference{Name: blueprint}
	return sc
}

// The blueprint's cluster provisioning arm renders in list order: every component of a later plane
// depends on every component of the plane before it, on top of the plane's own dependsOn, and
// names are prefixed with the plane name. This is what keeps the substrate plane ahead of the
// runtime plane without a dependsOn in the blueprint.
var _ = It("ResolveInfraComponentsOrdersProvisioningPlanes", func() {
	sc := provisionSpoke("platform")
	bp := &v1beta1.ClusterBlueprint{
		ObjectMeta: metav1.ObjectMeta{Name: "platform", Namespace: sc.Namespace},
		Spec: v1beta1.ClusterBlueprintSpec{
			ClusterProvisioning: []v1beta1.BlueprintProvisioningPlane{
				{Name: "eks", Ref: v1beta1.BlueprintReference{Name: "eks-capi-foundation"}},
				{Name: "runtime", Ref: v1beta1.BlueprintReference{Name: "infra-runtime"}},
			},
		},
	}
	eks := provisioningPlane("eks-capi-foundation", planeComponent("cluster", "eks-capi"))
	rt := provisioningPlane("infra-runtime",
		planeComponent("crds", "k8s-objects"),
		planeComponent("cluster-core", "helmchart", "crds"))
	r := newTestReconciler(GinkgoT(), sc, bp, eks, rt)

	comps, err := r.resolveInfraComponents(context.Background(), sc)
	Expect(err).NotTo(HaveOccurred())
	Expect(componentNames(comps)).To(Equal([]string{"eks-cluster", "runtime-crds", "runtime-cluster-core"}))
	Expect(comps[0].DependsOn).To(BeEmpty(), "the first plane waits on nothing")
	Expect(comps[1].DependsOn).To(ConsistOf("eks-cluster"), "a later plane waits on the whole plane before it")
	Expect(comps[2].DependsOn).To(ConsistOf("runtime-crds", "eks-cluster"), "the plane's own dependsOn is kept, prefixed, and the previous plane is added")
})

// A provision SpokeCluster whose blueprint has no cluster provisioning arm has nothing to create the
// cluster with. That is an error on the render, named after the blueprint, not a silent
// connect.
var _ = It("ResolveInfraComponentsRequiresAProvisioningArm", func() {
	sc := provisionSpoke("spoke-only")
	bp := &v1beta1.ClusterBlueprint{
		ObjectMeta: metav1.ObjectMeta{Name: "spoke-only", Namespace: sc.Namespace},
		Spec: v1beta1.ClusterBlueprintSpec{
			Planes: []v1beta1.BlueprintPlane{{Name: "policy", Ref: v1beta1.BlueprintReference{Name: "foundation-policy"}}},
		},
	}
	r := newTestReconciler(GinkgoT(), sc, bp)

	_, err := r.resolveInfraComponents(context.Background(), sc)
	Expect(err).To(MatchError(ContainSubstring("no provisioning planes")))
	Expect(err).To(MatchError(ContainSubstring("spoke-only")))
})

// ClusterPlane has no revisions, so a pinned provisioning plane is refused rather than
// rendered from the live plane as if the pin were honoured.
var _ = It("ResolveInfraComponentsRefusesAPinnedProvisioningPlane", func() {
	sc := provisionSpoke("pinned")
	bp := &v1beta1.ClusterBlueprint{
		ObjectMeta: metav1.ObjectMeta{Name: "pinned", Namespace: sc.Namespace},
		Spec: v1beta1.ClusterBlueprintSpec{
			ClusterProvisioning: []v1beta1.BlueprintProvisioningPlane{
				{Name: "eks", Ref: v1beta1.BlueprintReference{Name: "eks-capi-foundation", Revision: "eks-capi-foundation-abc12345"}},
			},
		},
	}
	r := newTestReconciler(GinkgoT(), sc, bp, provisioningPlane("eks-capi-foundation", planeComponent("cluster", "eks-capi")))

	_, err := r.resolveInfraComponents(context.Background(), sc)
	Expect(err).To(MatchError(ContainSubstring("pins ref.revision")))
})

// A blueprint with a cluster provisioning arm and no spoke planes has nothing to dispatch: the
// revision step is skipped (nil bundle, no error) instead of snapshotting an empty revision
// the CRD would refuse.
var _ = It("EnsureRevisionsSkipsAProvisioningOnlyBlueprint", func() {
	sc := provisionSpoke("infra-only")
	bp := &v1beta1.ClusterBlueprint{
		ObjectMeta: metav1.ObjectMeta{Name: "infra-only", Namespace: sc.Namespace},
		Spec: v1beta1.ClusterBlueprintSpec{
			ClusterProvisioning: []v1beta1.BlueprintProvisioningPlane{
				{Name: "eks", Ref: v1beta1.BlueprintReference{Name: "eks-capi-foundation"}},
			},
		},
	}
	r := newTestReconciler(GinkgoT(), sc, bp)

	bundle, err := r.ensureRevisions(context.Background(), sc)
	Expect(err).NotTo(HaveOccurred())
	Expect(bundle).To(BeNil())

	revs := &v1beta1.ClusterBlueprintRevisionList{}
	Expect(r.List(context.Background(), revs)).To(Succeed())
	Expect(revs.Items).To(BeEmpty(), "nothing is snapshotted for a provisioning-only blueprint")
})
