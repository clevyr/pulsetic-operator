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

package controller

import (
	"context"
	"errors"
	"time"

	pulseticv1 "github.com/clevyr/pulsetic-operator/api/v1"
	"github.com/clevyr/pulsetic-operator/internal/maintenance"
	"github.com/clevyr/pulsetic-operator/internal/pulsetic"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// MonitorReconciler reconciles a Monitor object.
type MonitorReconciler struct {
	client.Client
	Scheme   *runtime.Scheme
	Recorder events.EventRecorder

	// MaintenanceNamespaceSelector limits maintenance pauses to monitors in matching namespaces.
	// Nil matches every namespace.
	MaintenanceNamespaceSelector labels.Selector
}

//+kubebuilder:rbac:groups=pulsetic.clevyr.com,resources=monitors,verbs=get;list;watch;create;update;patch;delete
//+kubebuilder:rbac:groups=pulsetic.clevyr.com,resources=monitors/status,verbs=get;update;patch
//+kubebuilder:rbac:groups=pulsetic.clevyr.com,resources=monitors/finalizers,verbs=update
//+kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch
//+kubebuilder:rbac:groups=pulsetic.clevyr.com,resources=accounts,verbs=get;list;watch
//+kubebuilder:rbac:groups=core,resources=namespaces,verbs=get;list;watch

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.20.2/pkg/reconcile
func (r *MonitorReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	start := time.Now()
	_ = log.FromContext(ctx)

	monitor := &pulseticv1.Monitor{}
	if err := r.Get(ctx, req.NamespacedName, monitor); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if monitor.Spec.Suspend {
		return ctrl.Result{}, nil
	}

	account := &pulseticv1.Account{}
	if err := GetAccount(ctx, r.Client, account, monitor.Spec.Account.Name); err != nil {
		r.Recorder.Eventf(monitor, nil, corev1.EventTypeWarning, "GetAccountFailed", "GetAccount", "%v", err)
		return ctrl.Result{}, err
	}

	apiKey, err := GetAPIKey(ctx, r.Client, account)
	if err != nil {
		r.Recorder.Eventf(monitor, nil, corev1.EventTypeWarning, "GetAPIKeyFailed", "GetAPIKey", "%v", err)
		r.Recorder.Eventf(account, nil, corev1.EventTypeWarning, "GetAPIKeyFailed", "GetAPIKey", "%v", err)
		return ctrl.Result{}, err
	}
	psclient := pulsetic.NewClient(apiKey)

	const myFinalizerName = "pulsetic.clevyr.com/finalizer"
	if !monitor.DeletionTimestamp.IsZero() {
		// Object is being deleted
		if controllerutil.ContainsFinalizer(monitor, myFinalizerName) {
			if monitor.Spec.Prune && monitor.Status.Ready {
				if err := psclient.Monitors().Delete(ctx, monitor.Status.ID); err != nil {
					r.Recorder.Eventf(monitor, nil, corev1.EventTypeWarning,
						"DeleteMonitorFailed", "DeleteMonitor", "%v", err,
					)
					return ctrl.Result{}, err
				}

				r.Recorder.Eventf(monitor, nil, corev1.EventTypeNormal,
					"DeleteMonitorSucceeded", "DeleteMonitor",
					"Deleted monitor %q in %v", monitor.Name, time.Since(start),
				)
			}

			controllerutil.RemoveFinalizer(monitor, myFinalizerName)
			if err := r.Update(ctx, monitor); err != nil {
				r.Recorder.Eventf(monitor, nil, corev1.EventTypeWarning,
					"RemoveFinalizerFailed", "RemoveFinalizer", "%v", err,
				)
				return ctrl.Result{}, err
			}
		}

		return ctrl.Result{}, nil
	}

	now := time.Now()
	inMaintenance := account.Status.Maintenance.Active(now)
	if inMaintenance {
		if inMaintenance, err = r.maintenanceApplies(ctx, monitor.Namespace); err != nil {
			r.Recorder.Eventf(monitor, nil, corev1.EventTypeWarning, "GetNamespaceFailed", "GetNamespace", "%v", err)
			return ctrl.Result{}, err
		}
	}
	params := monitor.Spec.Monitor.ToMonitor(account.Spec.MonitorDefaults).EditParams()
	var maintenancePaused bool

	psmonitor, err := tryFindMonitor(ctx, psclient, monitor.Status.ID, monitor.Spec.Monitor.URL)
	if err != nil {
		if !errors.Is(err, pulsetic.ErrMonitorNotFound) {
			r.Recorder.Eventf(monitor, nil, corev1.EventTypeWarning, "FindMonitorFailed", "FindMonitor", "%v", err)
			return ctrl.Result{}, err
		}

		psmonitor, err = psclient.Monitors().Create(ctx, monitor.Spec.Monitor.ToMonitor(account.Spec.MonitorDefaults))
		if err != nil {
			r.Recorder.Eventf(monitor, nil, corev1.EventTypeWarning, "CreateMonitorFailed", "CreateMonitor", "%v", err)
			return ctrl.Result{}, err
		}
		params.IsRunning, maintenancePaused = maintenance.DesiredRunning(
			monitor.Spec.Monitor.DesiredRunning(), psmonitor.IsRunning, inMaintenance, monitor.Status.MaintenancePaused,
		)
		if params.IsRunning != nil && *params.IsRunning != psmonitor.IsRunning {
			if psmonitor, err = psclient.Monitors().UpdateParams(ctx, psmonitor.ID, params); err != nil {
				r.Recorder.Eventf(
					monitor,
					nil,
					corev1.EventTypeWarning,
					"UpdateMonitorFailed",
					"UpdateMonitor",
					"%v",
					err,
				)
				return ctrl.Result{}, err
			}
		}
		r.Recorder.Eventf(monitor, nil, corev1.EventTypeNormal,
			"CreateMonitorSucceeded", "CreateMonitor",
			"Created monitor %q in %v, next run in %v", monitor.Name, time.Since(start), monitor.Spec.Interval.Duration,
		)
	} else {
		params.IsRunning, maintenancePaused = maintenance.DesiredRunning(
			monitor.Spec.Monitor.DesiredRunning(), psmonitor.IsRunning, inMaintenance, monitor.Status.MaintenancePaused,
		)
		if !params.Matches(psmonitor) {
			psmonitor, err = psclient.Monitors().UpdateParams(ctx, psmonitor.ID, params)
			if err != nil {
				r.Recorder.Eventf(
					monitor,
					nil,
					corev1.EventTypeWarning,
					"UpdateMonitorFailed",
					"UpdateMonitor",
					"%v",
					err,
				)
				return ctrl.Result{}, err
			}

			r.Recorder.Eventf(
				monitor,
				nil,
				corev1.EventTypeNormal,
				"UpdateMonitorSucceeded",
				"UpdateMonitor",
				"Updated monitor %q in %v, next run in %v",
				monitor.Name,
				time.Since(start),
				monitor.Spec.Interval.Duration,
			)
		}
	}

	if monitor.Spec.Account.Name == "" {
		monitor.Spec.Account.Name = account.Name
		if err := r.Update(ctx, monitor); err != nil {
			r.Recorder.Eventf(monitor, nil, corev1.EventTypeWarning, "UpdateMonitorFailed", "UpdateMonitor", "%v", err)
			return ctrl.Result{}, err
		}
	}

	monitor.Status.Ready = true
	monitor.Status.ID = psmonitor.ID
	monitor.Status.Running = psmonitor.IsRunning
	monitor.Status.MaintenancePaused = maintenancePaused
	monitor.Status.Status = 0
	if psmonitor.IsRunning {
		monitor.Status.Status = 1
	}
	if err := r.Status().Update(ctx, monitor); err != nil {
		r.Recorder.Eventf(monitor, nil, corev1.EventTypeWarning, "UpdateStatusFailed", "UpdateStatus", "%v", err)
		return ctrl.Result{}, err
	}

	if !controllerutil.ContainsFinalizer(monitor, myFinalizerName) {
		controllerutil.AddFinalizer(monitor, myFinalizerName)
		if err := r.Update(ctx, monitor); err != nil {
			r.Recorder.Eventf(monitor, nil, corev1.EventTypeWarning, "AddFinalizerFailed", "AddFinalizer", "%v", err)
			return ctrl.Result{}, err
		}
	}

	requeueAfter := monitor.Spec.Interval.Duration
	if inMaintenance {
		if untilEnd := account.Status.Maintenance.Until.Sub(now) + time.Second; untilEnd < requeueAfter {
			requeueAfter = untilEnd
		}
	}
	return ctrl.Result{RequeueAfter: requeueAfter}, nil
}

const SourceRefIndex = "status.sourceRef"

func indexSourceRef(rawObj client.Object) []string {
	monitor := rawObj.(*pulseticv1.Monitor) //nolint:errcheck
	if monitor.Status.SourceRef == nil {
		return nil
	}
	return []string{monitor.Status.SourceRef.Kind + "/" + monitor.Status.SourceRef.Name}
}

// SetupWithManager sets up the controller with the Manager.
func (r *MonitorReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if err := mgr.GetFieldIndexer().
		IndexField(context.Background(), &pulseticv1.Monitor{}, SourceRefIndex, indexSourceRef); err != nil {
		return err
	}

	return ctrl.NewControllerManagedBy(mgr).
		For(&pulseticv1.Monitor{}, builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Watches(
			&pulseticv1.Account{},
			handler.EnqueueRequestsFromMapFunc(r.monitorsForAccount),
			builder.WithPredicates(maintenanceChangedPredicate()),
		).
		Named("monitor").
		Complete(r)
}

func (r *MonitorReconciler) maintenanceApplies(ctx context.Context, namespace string) (bool, error) {
	if r.MaintenanceNamespaceSelector == nil || r.MaintenanceNamespaceSelector.Empty() {
		return true, nil
	}

	ns := &corev1.Namespace{}
	if err := r.Get(ctx, client.ObjectKey{Name: namespace}, ns); err != nil {
		return false, err
	}
	return r.MaintenanceNamespaceSelector.Matches(labels.Set(ns.Labels)), nil
}

func (r *MonitorReconciler) monitorsForAccount(ctx context.Context, obj client.Object) []reconcile.Request {
	account, ok := obj.(*pulseticv1.Account)
	if !ok {
		return nil
	}

	list := &pulseticv1.MonitorList{}
	if err := r.List(ctx, list); err != nil {
		log.FromContext(ctx).Error(err, "Failed to list monitors for account", "account", account.Name)
		return nil
	}

	requests := make([]reconcile.Request, 0, len(list.Items))
	for _, monitor := range list.Items {
		name := monitor.Spec.Account.Name
		if name != account.Name && (name != "" || !account.Spec.IsDefault) {
			continue
		}
		if !monitor.Status.MaintenancePaused {
			applies, err := r.maintenanceApplies(ctx, monitor.Namespace)
			if err != nil {
				log.FromContext(ctx).Error(err, "Failed to check maintenance namespace", "namespace", monitor.Namespace)
			} else if !applies {
				continue
			}
		}
		requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&monitor)})
	}
	return requests
}

func maintenanceChangedPredicate() predicate.Funcs {
	return predicate.Funcs{
		CreateFunc:  func(event.CreateEvent) bool { return false },
		DeleteFunc:  func(event.DeleteEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return false },
		UpdateFunc: func(e event.UpdateEvent) bool {
			oldAccount, ok := e.ObjectOld.(*pulseticv1.Account)
			if !ok {
				return false
			}
			newAccount, ok := e.ObjectNew.(*pulseticv1.Account)
			if !ok {
				return false
			}
			return !equality.Semantic.DeepEqual(oldAccount.Status.Maintenance, newAccount.Status.Maintenance)
		},
	}
}

func tryFindMonitor(ctx context.Context, c pulsetic.Client, id int64, url string) (pulsetic.Monitor, error) {
	if id != 0 {
		if psmonitor, err := c.Monitors().Get(ctx, pulsetic.FindByID(id)); err == nil {
			return psmonitor, nil
		} else if !errors.Is(err, pulsetic.ErrMonitorNotFound) {
			return pulsetic.Monitor{}, err
		}
	}

	return c.Monitors().Get(ctx, pulsetic.FindByURL(url))
}
