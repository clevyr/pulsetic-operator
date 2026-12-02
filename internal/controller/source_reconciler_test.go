package controller

import (
	"strings"
	"testing"

	pulseticv1 "github.com/clevyr/pulsetic-operator/api/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestFindMonitorsScopedToNamespace(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := pulseticv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	newMonitor := func(namespace string) *pulseticv1.Monitor {
		return &pulseticv1.Monitor{
			ObjectMeta: metav1.ObjectMeta{Name: "wordpress", Namespace: namespace},
			Status: pulseticv1.MonitorStatus{
				SourceRef: &corev1.TypedLocalObjectReference{Kind: "HTTPRoute", Name: "wordpress"},
			},
		}
	}

	c := fake.NewClientBuilder().
		WithScheme(scheme).
		WithIndex(&pulseticv1.Monitor{}, SourceRefIndex, indexSourceRef).
		WithObjects(newMonitor("a"), newMonitor("b")).
		WithStatusSubresource(&pulseticv1.Monitor{}).
		Build()
	r := &SourceReconciler{Client: c}

	for _, namespace := range []string{"a", "b"} {
		list, err := r.findMonitors(t.Context(), "HTTPRoute", namespace, "wordpress")
		if err != nil {
			t.Fatal(err)
		}
		if len(list.Items) != 1 || list.Items[0].Namespace != namespace {
			t.Fatalf("namespace %q: got %d monitors, want only the one in %q", namespace, len(list.Items), namespace)
		}
	}

	list, err := r.findMonitors(t.Context(), "HTTPRoute", "c", "wordpress")
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 0 {
		t.Fatalf("namespace %q: got %d monitors, want none", "c", len(list.Items))
	}
}

func TestReconcileSourceSkipsUnchangedMonitor(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := pulseticv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	source := &corev1.Service{ObjectMeta: metav1.ObjectMeta{
		Name:        "app",
		Namespace:   "default",
		Annotations: map[string]string{AnnotationPrefix + EnabledAnnotation: "true"},
	}}
	c := fake.NewClientBuilder().
		WithScheme(scheme).
		WithIndex(&pulseticv1.Monitor{}, SourceRefIndex, indexSourceRef).
		WithObjects(source).
		WithStatusSubresource(&pulseticv1.Monitor{}).
		Build()
	recorder := events.NewFakeRecorder(10)
	r := &SourceReconciler{Client: c, Recorder: recorder}
	getValues := func(client.Object, map[string]string) (string, error) { return "https://example.com", nil }

	reconcile := func() {
		t.Helper()
		if err := c.Get(t.Context(), client.ObjectKeyFromObject(source), source); err != nil {
			t.Fatal(err)
		}
		if err := r.ReconcileSource(t.Context(), source, "HTTPRoute", getValues); err != nil {
			t.Fatal(err)
		}
	}
	monitorVersion := func() string {
		t.Helper()
		m := &pulseticv1.Monitor{}
		if err := c.Get(t.Context(), client.ObjectKey{Namespace: "default", Name: "app"}, m); err != nil {
			t.Fatal(err)
		}
		return m.ResourceVersion
	}

	reconcile()
	if got := <-recorder.Events; !strings.Contains(got, "CreateMonitorSucceeded") {
		t.Fatalf("first reconcile: got event %q, want CreateMonitorSucceeded", got)
	}
	version := monitorVersion()

	reconcile()
	select {
	case got := <-recorder.Events:
		t.Fatalf("unchanged reconcile emitted event %q", got)
	default:
	}
	if got := monitorVersion(); got != version {
		t.Fatalf("unchanged reconcile wrote the monitor: resourceVersion %s -> %s", version, got)
	}

	source.Annotations[AnnotationPrefix+"monitor.name"] = "ignored"
	source.Annotations[AnnotationPrefix+"interval"] = "1h"
	if err := c.Update(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	reconcile()
	if got := <-recorder.Events; !strings.Contains(got, "UpdateMonitorSucceeded") {
		t.Fatalf("changed reconcile: got event %q, want UpdateMonitorSucceeded", got)
	}
}
