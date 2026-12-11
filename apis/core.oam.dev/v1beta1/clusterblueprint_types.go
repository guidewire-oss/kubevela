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

package v1beta1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// LifecyclePhase is the stage of the spoke's lifecycle a blueprint plane runs in.
type LifecyclePhase string

const (
	// LifecyclePhaseClusterInit runs first: planes that prepare the cluster
	// before anything else is provisioned, such as CNI or cluster-wide policy.
	LifecyclePhaseClusterInit LifecyclePhase = "clusterInit"
	// LifecyclePhasePlaneProvisioning runs second: the infrastructure planes
	// themselves. It is the default for a plane that names no phase.
	LifecyclePhasePlaneProvisioning LifecyclePhase = "planeProvisioning"
	// LifecyclePhaseHealthValidation runs last: planes that check the
	// provisioned cluster once every other plane is healthy.
	LifecyclePhaseHealthValidation LifecyclePhase = "healthValidation"
)

// BlueprintPlane is one plane in a blueprint's composition.
type BlueprintPlane struct {
	// Name is the plane's name within the blueprint and the prefix of every
	// component name the hub renders from it. The rendered Application
	// component is "<plane>-<component>", which must be a DNS-1123 label, so
	// each half is capped at 31 characters.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=31
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Name string `json:"name"`

	// Ref points at the ClusterPlane in the same namespace as the blueprint.
	// ClusterPlane has no revisions yet, so a non-empty ref.revision is refused
	// rather than ignored.
	Ref BlueprintReference `json:"ref"`

	// Phase is the lifecycle stage the plane belongs to on the spoke. Stages run
	// in order clusterInit, planeProvisioning, healthValidation; a plane that
	// names none is plane provisioning.
	// +kubebuilder:validation:Enum=clusterInit;planeProvisioning;healthValidation
	// +kubebuilder:default=planeProvisioning
	// +optional
	Phase LifecyclePhase `json:"phase,omitempty"`

	// DependsOn names planes of the same blueprint that must be healthy first.
	// Spoke-side only: the hub orders provisioning planes by their list position.
	// +optional
	DependsOn []string `json:"dependsOn,omitempty"`
}

// ClusterBlueprintSpec composes planes into a complete cluster specification.
// BlueprintProvisioningPlane is one hub-side plane of a blueprint: the substrate that
// creates the cluster, or the runtime the hub installs on it through the gateway. The
// hub renders these planes into its own Application, in list order, before the spoke
// exists; nothing in this list is ever dispatched to the spoke.
type BlueprintProvisioningPlane struct {
	// Name is the plane's name within the blueprint and the prefix of every
	// component name the hub renders from it ("<plane>-<component>", a DNS-1123
	// label, so each half is capped at 31 characters).
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=31
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	Name string `json:"name"`

	// Ref points at the ClusterPlane in the same namespace as the blueprint.
	// ClusterPlane has no revisions yet, so a non-empty ref.revision is refused.
	Ref BlueprintReference `json:"ref"`
}

// +kubebuilder:validation:XValidation:rule="(has(self.clusterProvisioning) && size(self.clusterProvisioning) > 0) || (has(self.planes) && size(self.planes) > 0)",message="a blueprint needs at least one cluster provisioning plane or one plane"
type ClusterBlueprintSpec struct {
	// Description is free text for operators.
	// +optional
	Description string `json:"description,omitempty"`

	// ClusterProvisioning are the hub-side planes, run in list order on the hub before the
	// spoke is reachable: the substrate that creates the cluster, then the runtime the
	// hub pushes onto it. Each plane's components depend on every component of the
	// plane before it, so the order needs no dependsOn. Required for SpokeCluster modes
	// provision and adopt; a connect SpokeCluster never renders them.
	// +optional
	ClusterProvisioning []BlueprintProvisioningPlane `json:"clusterProvisioning,omitempty"`

	// Planes are the spoke-side planes, composed in order. They are snapshotted into a
	// ClusterBlueprintRevision and dispatched once the spoke is Connected; the spoke
	// renders them by lifecycle phase.
	// +optional
	Planes []BlueprintPlane `json:"planes,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:categories={oam},shortName=cbp
// +kubebuilder:printcolumn:name="DESCRIPTION",type=string,JSONPath=`.spec.description`
// +kubebuilder:printcolumn:name="AGE",type=date,JSONPath=`.metadata.creationTimestamp`
// +genclient
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// ClusterBlueprint is a complete cluster specification made of ClusterPlanes.
// Phase 2 POC shape: no revisions, no publishing; resolved by name.
type ClusterBlueprint struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec ClusterBlueprintSpec `json:"spec"`
}

// +kubebuilder:object:root=true

// ClusterBlueprintList contains a list of ClusterBlueprint.
type ClusterBlueprintList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ClusterBlueprint `json:"items"`
}
