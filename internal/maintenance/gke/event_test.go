package gke

import (
	"testing"
	"time"

	pulseticv1 "github.com/clevyr/pulsetic-operator/api/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	operation        = "operation-1793515008193-67e22964-a56b-40c9-9505-b0a52cd7b20b"
	startPayload     = `{"resourceType":"NODE_POOL","operation":"` + operation + `","operationStartTime":"2026-11-01T06:36:48.193194856Z","currentVersion":"1.34.11-gke.1056000","targetVersion":"1.35.8-gke.1439001","resource":"projects/fennec-motus/locations/us-central1/clusters/fennec/nodePools/octo-manatee"}`
	endPayload       = `{"resourceType":"NODE_POOL","operation":"` + operation + `","startTime":"2026-11-01T06:36:48.193194856Z","endTime":"2026-11-01T06:59:17.927586581Z","currentVersion":"1.34.11-gke.1056000","targetVersion":"1.35.8-gke.1439001","resource":"projects/fennec-motus/locations/us-central1/clusters/fennec/nodePools/octo-manatee","state":"SUCCEEDED","eventType":"UPGRADE_LIFECYCLE"}`
	masterPayload    = `{"resourceType":"MASTER","operation":"operation-1795343877424-705a12ee-cfc0-44e2-a308-3b64d0c04ed0","operationStartTime":"2026-11-22T10:37:57.424483523Z","currentVersion":"1.35.8-gke.1439001","targetVersion":"1.35.8-gke.1439001"}`
	availablePayload = `{"version":"1.34.12-gke.1011000","resourceType":"NODE_POOL","releaseChannel":{"channel":"STABLE"},"resource":"projects/fennec-motus/locations/us-central1/clusters/fennec/nodePools/octo-manatee"}`
)

func TestClassify(t *testing.T) {
	tests := []struct {
		name    string
		typeURL string
		payload string
		want    action
	}{
		{"node pool upgrade started", typeUpgradeEvent, startPayload, actionStart},
		{"node pool upgrade finished", typeUpgradeInfoEvent, endPayload, actionEnd},
		{"master upgrade started", typeUpgradeEvent, masterPayload, actionNone},
		{
			"upgrade available",
			"type.googleapis.com/google.container.v1beta1.UpgradeAvailableEvent",
			availablePayload,
			actionNone,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _, err := classify(map[string]string{attrTypeURL: tt.typeURL, attrPayload: tt.payload})
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestReason(t *testing.T) {
	_, p, err := classify(map[string]string{attrTypeURL: typeUpgradeEvent, attrPayload: startPayload})
	require.NoError(t, err)
	assert.Equal(
		t,
		"GKE node pool upgrade fennec/octo-manatee",
		reason(map[string]string{attrClusterName: "fennec"}, p),
	)
}

func TestStartWindow(t *testing.T) {
	now := time.Date(2026, 11, 1, 6, 37, 0, 0, time.UTC)
	maxDuration := 2 * time.Hour

	got, changed := startWindow(nil, operation, "upgrade", now, maxDuration)
	assert.True(t, changed)
	assert.Equal(t, operation, got.Operation)
	assert.True(t, got.Until.Equal(&metav1.Time{Time: now.Add(maxDuration)}))

	_, changed = startWindow(got, operation, "upgrade", now.Add(time.Minute), maxDuration)
	assert.False(t, changed, "a redelivered start event should not extend the window")

	later := &pulseticv1.MaintenanceWindow{Operation: "other", Until: metav1.NewTime(now.Add(3 * time.Hour))}
	got, changed = startWindow(later, operation, "upgrade", now, maxDuration)
	assert.True(t, changed)
	assert.Equal(t, operation, got.Operation)
	assert.True(t, got.Until.Equal(&later.Until), "an overlapping window keeps the later deadline")
}

func TestEndWindow(t *testing.T) {
	_, p, err := classify(map[string]string{attrTypeURL: typeUpgradeInfoEvent, attrPayload: endPayload})
	require.NoError(t, err)
	grace := 15 * time.Minute
	cur := &pulseticv1.MaintenanceWindow{Operation: operation, Until: metav1.NewTime(p.EndTime.Add(time.Hour))}

	got, changed := endWindow(cur, operation, p.EndTime, p.EndTime.Add(time.Second), grace)
	assert.True(t, changed)
	assert.True(t, got.Until.Equal(&metav1.Time{Time: p.EndTime.Add(grace)}))

	got, changed = endWindow(cur, operation, p.EndTime, p.EndTime.Add(time.Hour), grace)
	assert.True(t, changed)
	assert.Nil(t, got, "a late completion event clears the window")

	got, changed = endWindow(cur, "other", p.EndTime, p.EndTime, grace)
	assert.False(t, changed)
	assert.Same(t, cur, got)

	short := &pulseticv1.MaintenanceWindow{Operation: operation, Until: metav1.NewTime(p.EndTime.Add(time.Minute))}
	_, changed = endWindow(short, operation, p.EndTime, p.EndTime, grace)
	assert.False(t, changed, "completion never extends the window")
}

func TestSubscriptionProject(t *testing.T) {
	project, ok := subscriptionProject("projects/fennec-motus/subscriptions/pulsetic-operator")
	assert.True(t, ok)
	assert.Equal(t, "fennec-motus", project)

	_, ok = subscriptionProject("pulsetic-operator")
	assert.False(t, ok)
}
