/*
Copyright 2025.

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

package v1

import (
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// AccountSpec defines the desired state of Account.
type AccountSpec struct {
	//+kubebuilder:default:=false
	IsDefault bool `json:"isDefault,omitempty"`

	// APIKeySecretRef references the secret that contains the Pulsetic API key.
	APIKeySecretRef corev1.SecretKeySelector `json:"apiKeySecretRef"`

	// MonitorDefaults sets default values for monitors in this account.
	//+optional
	MonitorDefaults *MonitorDefaults `json:"monitorDefaults,omitzero"`
}

// AccountStatus defines the observed state of Account.
type AccountStatus struct {
	Ready bool `json:"ready"`

	// Maintenance pauses this account's monitors until it ends.
	//+optional
	Maintenance *MaintenanceWindow `json:"maintenance,omitempty"`
}

// MaintenanceWindow pauses monitors until a deadline.
type MaintenanceWindow struct {
	// Reason describes what started the maintenance.
	Reason string `json:"reason"`

	// Operation identifies the operation that started the maintenance, so its completion can end it.
	//+optional
	Operation string `json:"operation,omitempty"`

	// Until is when the maintenance ends.
	Until metav1.Time `json:"until"`
}

// Active reports whether the maintenance window is in effect at now.
func (m *MaintenanceWindow) Active(now time.Time) bool {
	return m != nil && now.Before(m.Until.Time)
}

//+kubebuilder:object:root=true
//+kubebuilder:subresource:status
//+kubebuilder:resource:scope=Cluster
//+kubebuilder:printcolumn:name="Ready",type="boolean",JSONPath=".status.ready"
//+kubebuilder:printcolumn:name="Default",type="boolean",JSONPath=".spec.isDefault"
//+kubebuilder:printcolumn:name="Maintenance Until",type="date",JSONPath=".status.maintenance.until"
//+kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"

// Account is the Schema for the accounts API.
type Account struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   AccountSpec   `json:"spec,omitempty"`
	Status AccountStatus `json:"status,omitempty"`
}

//+kubebuilder:object:root=true

// AccountList contains a list of Account.
type AccountList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Account `json:"items"`
}
