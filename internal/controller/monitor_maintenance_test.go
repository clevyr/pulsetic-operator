package controller

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestMaintenanceApplies(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))

	namespace := func(name string) *corev1.Namespace {
		return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
			Name:   name,
			Labels: map[string]string{corev1.LabelMetadataName: name},
		}}
	}
	c := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(namespace("pulsetic-system"), namespace("app-prod")).
		Build()

	const excludeSystem = "kubernetes.io/metadata.name!=pulsetic-system"
	tests := []struct {
		name      string
		selector  string
		namespace string
		want      bool
		wantErr   bool
	}{
		{"empty selector matches", "", "pulsetic-system", true, false},
		{"excluded namespace", excludeSystem, "pulsetic-system", false, false},
		{"other namespace", excludeSystem, "app-prod", true, false},
		{"missing namespace", excludeSystem, "missing", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			selector, err := labels.Parse(tt.selector)
			require.NoError(t, err)

			r := &MonitorReconciler{Client: c, MaintenanceNamespaceSelector: selector}
			got, err := r.maintenanceApplies(t.Context(), tt.namespace)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
