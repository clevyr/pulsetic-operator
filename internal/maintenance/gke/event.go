package gke

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	pulseticv1 "github.com/clevyr/pulsetic-operator/api/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	typeUpgradeEvent     = "type.googleapis.com/google.container.v1beta1.UpgradeEvent"
	typeUpgradeInfoEvent = "type.googleapis.com/google.container.v1beta1.UpgradeInfoEvent"

	attrTypeURL     = "type_url"
	attrPayload     = "payload"
	attrClusterName = "cluster_name"
)

type action int

const (
	actionNone action = iota
	actionStart
	actionEnd
)

type upgradePayload struct {
	ResourceType string    `json:"resourceType"`
	Operation    string    `json:"operation"`
	Resource     string    `json:"resource"`
	State        string    `json:"state"`
	EndTime      time.Time `json:"endTime"`
}

// classify maps a GKE cluster notification to the maintenance action it triggers.
// Only node pool upgrades start or end maintenance.
func classify(attributes map[string]string) (action, upgradePayload, error) {
	var p upgradePayload
	typeURL := attributes[attrTypeURL]
	if typeURL != typeUpgradeEvent && typeURL != typeUpgradeInfoEvent {
		return actionNone, p, nil
	}
	if err := json.Unmarshal([]byte(attributes[attrPayload]), &p); err != nil {
		return actionNone, p, fmt.Errorf("decode payload: %w", err)
	}
	if p.ResourceType != "NODE_POOL" || p.Operation == "" {
		return actionNone, p, nil
	}

	switch typeURL {
	case typeUpgradeEvent:
		return actionStart, p, nil
	case typeUpgradeInfoEvent:
		switch p.State {
		case "SUCCEEDED", "FAILED", "CANCELED":
			return actionEnd, p, nil
		}
	}
	return actionNone, p, nil
}

func reason(attributes map[string]string, p upgradePayload) string {
	pool := p.Resource[strings.LastIndex(p.Resource, "/")+1:]
	return fmt.Sprintf("GKE node pool upgrade %s/%s", attributes[attrClusterName], pool)
}

// startWindow returns the maintenance window to store when an upgrade starts, and whether it changed.
func startWindow(
	cur *pulseticv1.MaintenanceWindow, operation, reason string, now time.Time, maxDuration time.Duration,
) (*pulseticv1.MaintenanceWindow, bool) {
	until := now.Add(maxDuration)
	if cur.Active(now) {
		if cur.Operation == operation {
			return cur, false
		}
		if cur.Until.After(until) {
			until = cur.Until.Time
		}
	}
	return &pulseticv1.MaintenanceWindow{
		Reason:    reason,
		Operation: operation,
		Until:     metav1.NewTime(until),
	}, true
}

// endWindow returns the maintenance window to store when an upgrade ends, and whether it changed.
// It only shortens the window started by the same operation, and clears it once it has passed.
func endWindow(
	cur *pulseticv1.MaintenanceWindow, operation string, end, now time.Time, gracePeriod time.Duration,
) (*pulseticv1.MaintenanceWindow, bool) {
	if cur == nil || cur.Operation != operation {
		return cur, false
	}
	if end.IsZero() {
		end = now
	}
	until := end.Add(gracePeriod)
	if !until.After(now) {
		return nil, true
	}
	if !until.Before(cur.Until.Time) {
		return cur, false
	}
	updated := cur.DeepCopy()
	updated.Until = metav1.NewTime(until)
	return updated, true
}
