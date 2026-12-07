/*
Copyright 2026.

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
	"fmt"
	"net/netip"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	ddkubev1alpha1 "github.com/ddflare/ddkube/api/v1alpha1"
	"github.com/ddflare/ddkube/internal/dnsmanager"
)

// DNSRegistrationReconciler reconciles a DNSRegistration object
type DNSRegistrationReconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// NewDNSManager initializes the backend for a registration on each reconcile.
	NewDNSManager func(context.Context, *ddkubev1alpha1.DNSRegistration) (dnsmanager.Manager, error)
}

// +kubebuilder:rbac:groups=ddkube.ddflare.org,resources=dnsregistrations,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=ddkube.ddflare.org,resources=dnsregistrations/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=ddkube.ddflare.org,resources=dnsregistrations/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get;list;watch

// Reconcile observes the DNS record for a static ConfigMap registration.
func (r *DNSRegistrationReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	registration := &ddkubev1alpha1.DNSRegistration{}
	if err := r.Get(ctx, req.NamespacedName, registration); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !registration.DeletionTimestamp.IsZero() ||
		registration.Spec.Provider.Type != ddkubev1alpha1.DNSProviderConfigMap ||
		registration.Spec.Address == "" {
		return ctrl.Result{}, nil
	}

	manager, err := r.NewDNSManager(ctx, registration)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("initialize DNS manager: %w", err)
	}

	observed, lookupErr := manager.Resolve(registration.Spec.FQDN)
	ip, parseErr := netip.ParseAddr(observed)
	validObservation := lookupErr == nil && parseErr == nil && ip.Is4()

	ready := metav1.Condition{
		Type:               "Ready",
		ObservedGeneration: registration.Generation,
	}
	switch {
	case lookupErr != nil:
		ready.Status = metav1.ConditionUnknown
		ready.Reason = "LookupFailed"
		ready.Message = fmt.Sprintf("Could not resolve the DNS record: %v", lookupErr)
	case validObservation && observed == registration.Spec.Address:
		ready.Status = metav1.ConditionTrue
		ready.Reason = "AddressMatches"
		ready.Message = "Resolved address matches the desired IPv4 address"
	default:
		ready.Status = metav1.ConditionFalse
		ready.Reason = "AddressMismatch"
		ready.Message = "Resolved address does not match the desired IPv4 address"
	}

	status := &registration.Status
	statusChanged := meta.SetStatusCondition(&status.Conditions, ready)
	if validObservation && status.LastResolvedAddress != observed {
		status.LastResolvedAddress = observed
		statusChanged = true
	}
	if !statusChanged {
		return ctrl.Result{}, nil
	}

	return ctrl.Result{}, r.Status().Update(ctx, registration)
}

// SetupWithManager sets up the controller with the Manager.
func (r *DNSRegistrationReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&ddkubev1alpha1.DNSRegistration{}).
		Named("dnsregistration").
		Complete(r)
}
