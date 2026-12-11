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
	"github.com/crossplane/crossplane-runtime/v2/pkg/event"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/oam-dev/kubevela/apis/core.oam.dev/v1beta1"
)

type recordingRecorder struct {
	events []event.Event
}

func (r *recordingRecorder) Event(_ runtime.Object, e event.Event) {
	r.events = append(r.events, e)
}

func (r *recordingRecorder) WithAnnotations(_ ...string) event.Recorder { return r }

var _ = It("EmitStatusEventsTransitions", func() {
	rec := &recordingRecorder{}
	r := &Reconciler{record: rec}
	sc := &v1beta1.SpokeCluster{ObjectMeta: metav1.ObjectMeta{Name: "spoke", Namespace: "ns"}}

	prev := &v1beta1.SpokeClusterStatus{Connection: v1beta1.ConnectionStateUnknown}
	next := &v1beta1.SpokeClusterStatus{Connection: v1beta1.ConnectionStateConnected}
	setCondition(next, v1beta1.SpokeClusterConditionConnected, metav1.ConditionTrue, reasonProbeSucceeded, "spoke answered the authenticated probe")
	r.emitStatusEvents(sc, prev, next)
	Expect(rec.events).To(HaveLen(1), "want one ProbeSucceeded event, got %#v", rec.events)
	Expect(string(rec.events[0].Reason)).To(Equal(string(reasonProbeSucceeded)))

	rec.events = nil
	r.emitStatusEvents(sc, next, next)
	Expect(rec.events).To(BeEmpty(), "steady Connected must not re-emit")

	down := &v1beta1.SpokeClusterStatus{Connection: v1beta1.ConnectionStateDisconnected}
	setCondition(down, v1beta1.SpokeClusterConditionConnected, metav1.ConditionFalse, reasonProbeFailed, "timeout")
	r.emitStatusEvents(sc, next, down)
	Expect(rec.events).To(HaveLen(1), "want ProbeFailed warning, got %#v", rec.events)
	Expect(rec.events[0].Type).To(Equal(event.TypeWarning))
	Expect(string(rec.events[0].Reason)).To(Equal(string(reasonProbeFailed)))
})

var _ = It("EmitStatusEventsConditionFailures", func() {
	rec := &recordingRecorder{}
	r := &Reconciler{record: rec}
	sc := &v1beta1.SpokeCluster{ObjectMeta: metav1.ObjectMeta{Name: "spoke", Namespace: "ns"}}

	next := &v1beta1.SpokeClusterStatus{}
	setCondition(next, v1beta1.SpokeClusterConditionCredentialValid, metav1.ConditionFalse, reasonMaterializeFailed, "bad kubeconfig")
	r.emitStatusEvents(sc, &v1beta1.SpokeClusterStatus{}, next)
	Expect(rec.events).To(HaveLen(1), "want MaterializeFailed, got %#v", rec.events)
	Expect(string(rec.events[0].Reason)).To(Equal(string(reasonMaterializeFailed)))

	rec.events = nil
	r.emitStatusEvents(sc, next, next)
	Expect(rec.events).To(BeEmpty(), "unchanged False condition must not re-emit")
})

// Requirement 6.1. Before this, a discovery failure moved InfoSynced to False with
// nothing in `kubectl describe` to explain it.
var _ = It("EmitStatusEventsDiscoveryFailure", func() {
	resetSpokeMetrics()
	rec := &recordingRecorder{}
	r := &Reconciler{record: rec}
	sc := metricSpoke("tenant-a", "spoke-discovery")

	prev := &v1beta1.SpokeClusterStatus{Connection: v1beta1.ConnectionStateConnected}
	setCondition(prev, v1beta1.SpokeClusterConditionInfoSynced, metav1.ConditionTrue,
		reasonDiscoveryOK, "cluster inventory refreshed")
	next := prev.DeepCopy()
	setCondition(next, v1beta1.SpokeClusterConditionInfoSynced, metav1.ConditionFalse,
		reasonDiscoveryFailed, "nodes is forbidden")

	r.emitStatusEvents(sc, prev, next)
	Expect(rec.events).To(HaveLen(1))
	Expect(rec.events[0].Type).To(Equal(event.TypeWarning))
	Expect(string(rec.events[0].Reason)).To(Equal(reasonDiscoveryFailed))

	By("emitting once rather than once per probe interval", func() {
		// Requirement 6.4: a spoke whose RBAC keeps denying the node list stays quiet
		// after the first report.
		rec.events = nil
		r.emitStatusEvents(sc, next, next)
		Expect(rec.events).To(BeEmpty())
	})
})

// Requirements 6.2 and 6.3.
var _ = It("EmitGatewaySecretEvent", func() {
	rec := &recordingRecorder{}
	r := &Reconciler{record: rec}
	sc := metricSpoke("vela-system", "spoke-secret")

	r.emitGatewaySecretEvent(sc, registerCreated)
	Expect(rec.events).To(HaveLen(1))
	Expect(string(rec.events[0].Reason)).To(Equal(reasonGatewaySecretCreated))

	rec.events = nil
	r.emitGatewaySecretEvent(sc, registerUpdated)
	Expect(rec.events).To(HaveLen(1))
	Expect(string(rec.events[0].Reason)).To(Equal(reasonGatewaySecretUpdated))

	By("staying silent when the rewrite changed nothing", func() {
		// The steady state for a healthy spoke on a cached credential: identical content
		// rewritten every pass, and nothing worth telling an operator about.
		rec.events = nil
		r.emitGatewaySecretEvent(sc, registerUnchanged)
		Expect(rec.events).To(BeEmpty())
	})
})

// A Disconnected transition is reported under the Connected condition's own reason, so a
// changed cluster ID or a CA mismatch does not read as a failed probe.
var _ = It("EmitStatusEventsUsesTheConnectedReason", func() {
	for _, reason := range []string{reasonProbeFailed, reasonClusterIDChanged, reasonCAMismatch} {
		rec := &recordingRecorder{}
		r := &Reconciler{record: rec}
		sc := &v1beta1.SpokeCluster{ObjectMeta: metav1.ObjectMeta{Name: "spoke", Namespace: "ns"}}
		prev := &v1beta1.SpokeClusterStatus{Connection: v1beta1.ConnectionStateConnected}
		next := &v1beta1.SpokeClusterStatus{Connection: v1beta1.ConnectionStateDisconnected}
		setCondition(next, v1beta1.SpokeClusterConditionConnected, metav1.ConditionFalse, reason, "down")
		if reason == reasonClusterIDChanged {
			// Carried on InfoSynced as well; one event reports it.
			setCondition(next, v1beta1.SpokeClusterConditionInfoSynced, metav1.ConditionFalse, reason, "down")
		}
		r.emitStatusEvents(sc, prev, next)
		Expect(rec.events).To(HaveLen(1))
		Expect(string(rec.events[0].Reason)).To(Equal(reason))
	}
})

// A spoke that is already Disconnected and then answers as another cluster gets no
// Connected transition event, so the ClusterIDChanged report must still produce one, once.
var _ = It("EmitStatusEventsReportsClusterIDChangedWhileDisconnected", func() {
	rec := &recordingRecorder{}
	r := &Reconciler{record: rec}
	sc := &v1beta1.SpokeCluster{ObjectMeta: metav1.ObjectMeta{Name: "spoke", Namespace: "ns"}}
	prev := &v1beta1.SpokeClusterStatus{Connection: v1beta1.ConnectionStateDisconnected}
	setCondition(prev, v1beta1.SpokeClusterConditionConnected, metav1.ConditionFalse, reasonProbeFailed, "timeout")
	setCondition(prev, v1beta1.SpokeClusterConditionInfoSynced, metav1.ConditionTrue, reasonDiscoveryOK, "ok")
	next := prev.DeepCopy()
	setClusterIDChanged(next, "spoke answered as another cluster", metav1.Time{})

	r.emitStatusEvents(sc, prev, next)
	Expect(rec.events).To(HaveLen(1), "got %#v", rec.events)
	Expect(rec.events[0].Type).To(Equal(event.TypeWarning))
	Expect(string(rec.events[0].Reason)).To(Equal(reasonClusterIDChanged))

	rec.events = nil
	r.emitStatusEvents(sc, next, next)
	Expect(rec.events).To(BeEmpty(), "a standing report must not re-emit")
})

// InfraProvisioned is the one condition with a Normal in-flight reason: Provisioning is
// progress, not a fault, so it must not be reported as a Warning or counted as a
// condition failure.
var _ = It("EmitStatusEventsInfraProvisioned", func() {
	resetSpokeMetrics()
	rec := &recordingRecorder{}
	r := &Reconciler{record: rec}
	sc := metricSpoke("tenant-a", "spoke-provision")

	By("warning once when the blueprint cannot be resolved", func() {
		next := &v1beta1.SpokeClusterStatus{Connection: v1beta1.ConnectionStateUnknown}
		setCondition(next, v1beta1.SpokeClusterConditionInfraProvisioned, metav1.ConditionFalse,
			reasonBlueprintUnresolved, "reading ClusterBlueprint tenant-a/eks: not found")
		r.emitStatusEvents(sc, nil, next)
		Expect(rec.events).To(HaveLen(1))
		Expect(rec.events[0].Type).To(Equal(event.TypeWarning))
		Expect(string(rec.events[0].Reason)).To(Equal(reasonBlueprintUnresolved))
	})

	By("reporting normal progress when provisioning starts", func() {
		prev := &v1beta1.SpokeClusterStatus{Connection: v1beta1.ConnectionStateUnknown}
		setCondition(prev, v1beta1.SpokeClusterConditionInfraProvisioned, metav1.ConditionFalse,
			reasonBlueprintUnresolved, "reading ClusterBlueprint tenant-a/eks: not found")
		next := prev.DeepCopy()
		setCondition(next, v1beta1.SpokeClusterConditionInfraProvisioned, metav1.ConditionFalse,
			reasonProvisioning, "0/1 components healthy")
		rec.events = nil
		r.emitStatusEvents(sc, prev, next)
		Expect(rec.events).To(HaveLen(1))
		Expect(rec.events[0].Type).To(Equal(event.TypeNormal))
		Expect(string(rec.events[0].Reason)).To(Equal(reasonProvisioning))

		By("staying quiet while the same reason persists across passes", func() {
			rec.events = nil
			r.emitStatusEvents(sc, next, next)
			Expect(rec.events).To(BeEmpty())
		})
	})
})

// Bootstrapped follows the InfraProvisioned model: reaching True and the in-flight
// Bootstrapping reason are progress, every other False reason is a fault.
var _ = It("EmitStatusEventsBootstrapped", func() {
	resetSpokeMetrics()
	rec := &recordingRecorder{}
	r := &Reconciler{record: rec}
	sc := metricSpoke("tenant-a", "spoke-bootstrap")
	connected := &v1beta1.SpokeClusterStatus{Connection: v1beta1.ConnectionStateConnected}

	By("warning once when the plane cannot be resolved", func() {
		next := connected.DeepCopy()
		setCondition(next, v1beta1.SpokeClusterConditionBootstrapped, metav1.ConditionFalse,
			reasonBootstrapPlaneUnresolved, "reading ClusterPlane tenant-a/spoke-runtime: not found")
		r.emitStatusEvents(sc, connected, next)
		Expect(rec.events).To(HaveLen(1))
		Expect(rec.events[0].Type).To(Equal(event.TypeWarning))
		Expect(string(rec.events[0].Reason)).To(Equal(reasonBootstrapPlaneUnresolved))
		Expect(rec.events[0].Message).To(ContainSubstring("spoke-runtime"))

		rec.events = nil
		r.emitStatusEvents(sc, next, next)
		Expect(rec.events).To(BeEmpty(), "a persistent misconfiguration reports once")
	})

	By("reporting Bootstrapped when the runtime comes up", func() {
		prev := connected.DeepCopy()
		setCondition(prev, v1beta1.SpokeClusterConditionBootstrapped, metav1.ConditionFalse,
			reasonBootstrapping, "1/2 components healthy")
		next := connected.DeepCopy()
		setCondition(next, v1beta1.SpokeClusterConditionBootstrapped, metav1.ConditionTrue,
			reasonBootstrapped, "2/2 components healthy")
		rec.events = nil
		r.emitStatusEvents(sc, prev, next)
		Expect(rec.events).To(HaveLen(1))
		Expect(rec.events[0].Type).To(Equal(event.TypeNormal))
		Expect(string(rec.events[0].Reason)).To(Equal(reasonBootstrapped))
	})

	By("warning when a healthy runtime falls over", func() {
		prev := connected.DeepCopy()
		setCondition(prev, v1beta1.SpokeClusterConditionBootstrapped, metav1.ConditionTrue,
			reasonBootstrapped, "2/2 components healthy")
		next := connected.DeepCopy()
		setCondition(next, v1beta1.SpokeClusterConditionBootstrapped, metav1.ConditionFalse,
			reasonBootstrapFailed, "0/2 components healthy, application phase \"workflowFailed\"")
		rec.events = nil
		r.emitStatusEvents(sc, prev, next)
		Expect(rec.events).To(HaveLen(1))
		Expect(rec.events[0].Type).To(Equal(event.TypeWarning))
		Expect(string(rec.events[0].Reason)).To(Equal(reasonBootstrapFailed))
	})
})

// Dispatched follows the Bootstrapped model: reaching True and the in-flight reasons
// (Dispatching, WaitingForBootstrap) are progress, every other False reason is a fault.
var _ = It("EmitStatusEventsDispatched", func() {
	resetSpokeMetrics()
	rec := &recordingRecorder{}
	r := &Reconciler{record: rec}
	sc := metricSpoke("tenant-a", "spoke-dispatch")
	connected := &v1beta1.SpokeClusterStatus{Connection: v1beta1.ConnectionStateConnected}

	By("warning once when the blueprint cannot be resolved", func() {
		next := connected.DeepCopy()
		setCondition(next, v1beta1.SpokeClusterConditionDispatched, metav1.ConditionFalse,
			reasonBlueprintUnresolved, "reading ClusterBlueprint tenant-a/platform: not found")
		r.emitStatusEvents(sc, connected, next)
		Expect(rec.events).To(HaveLen(1))
		Expect(rec.events[0].Type).To(Equal(event.TypeWarning))
		Expect(string(rec.events[0].Reason)).To(Equal(reasonBlueprintUnresolved))

		rec.events = nil
		r.emitStatusEvents(sc, next, next)
		Expect(rec.events).To(BeEmpty(), "a persistent misconfiguration reports once")
	})

	By("reporting progress while the bundle ships", func() {
		next := connected.DeepCopy()
		setCondition(next, v1beta1.SpokeClusterConditionDispatched, metav1.ConditionFalse,
			reasonDispatching, "revision platform-1a2b3c4d: 1/3 components healthy")
		rec.events = nil
		r.emitStatusEvents(sc, connected, next)
		Expect(rec.events).To(HaveLen(1))
		Expect(rec.events[0].Type).To(Equal(event.TypeNormal))
		Expect(string(rec.events[0].Reason)).To(Equal(reasonDispatching))
	})

	By("reporting Dispatched when the bundle lands", func() {
		prev := connected.DeepCopy()
		setCondition(prev, v1beta1.SpokeClusterConditionDispatched, metav1.ConditionFalse, reasonDispatching, "shipping")
		next := connected.DeepCopy()
		setCondition(next, v1beta1.SpokeClusterConditionDispatched, metav1.ConditionTrue, reasonDispatched, "landed")
		rec.events = nil
		r.emitStatusEvents(sc, prev, next)
		Expect(rec.events).To(HaveLen(1))
		Expect(rec.events[0].Type).To(Equal(event.TypeNormal))
		Expect(string(rec.events[0].Reason)).To(Equal(reasonDispatched))
	})

	By("warning when a shipped bundle fails", func() {
		prev := connected.DeepCopy()
		setCondition(prev, v1beta1.SpokeClusterConditionDispatched, metav1.ConditionTrue, reasonDispatched, "landed")
		next := connected.DeepCopy()
		setCondition(next, v1beta1.SpokeClusterConditionDispatched, metav1.ConditionFalse, reasonDispatchFailed, "workflowFailed")
		rec.events = nil
		r.emitStatusEvents(sc, prev, next)
		Expect(rec.events).To(HaveLen(1))
		Expect(rec.events[0].Type).To(Equal(event.TypeWarning))
		Expect(string(rec.events[0].Reason)).To(Equal(reasonDispatchFailed))
	})
})

// SpokeReady reports only the arrival at True. Not-ready is the normal state of a spoke
// still provisioning, and ClusterAbsent is the steady state of every connect-only spoke,
// so neither may generate events.
var _ = It("EmitStatusEventsSpokeReady", func() {
	rec := &recordingRecorder{}
	r := &Reconciler{record: rec}
	sc := metricSpoke("tenant-a", "spoke-ready")
	connected := &v1beta1.SpokeClusterStatus{Connection: v1beta1.ConnectionStateConnected}

	notReady := connected.DeepCopy()
	setCondition(notReady, v1beta1.SpokeClusterConditionSpokeReady, metav1.ConditionFalse, reasonSpokeNotReady, "phase Provisioning")
	r.emitStatusEvents(sc, connected, notReady)
	absent := connected.DeepCopy()
	setCondition(absent, v1beta1.SpokeClusterConditionSpokeReady, metav1.ConditionFalse, reasonClusterAbsent, "no Cluster")
	r.emitStatusEvents(sc, connected, absent)
	Expect(rec.events).To(BeEmpty())

	ready := connected.DeepCopy()
	setCondition(ready, v1beta1.SpokeClusterConditionSpokeReady, metav1.ConditionTrue, reasonSpokeReady, "phase Ready, 2/2 planes healthy")
	r.emitStatusEvents(sc, notReady, ready)
	Expect(rec.events).To(HaveLen(1))
	Expect(rec.events[0].Type).To(Equal(event.TypeNormal))
	Expect(string(rec.events[0].Reason)).To(Equal(reasonSpokeReady))

	rec.events = nil
	r.emitStatusEvents(sc, ready, ready)
	Expect(rec.events).To(BeEmpty(), "steady Ready does not re-emit")
})
