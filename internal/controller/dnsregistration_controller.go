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
	"net"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	netutils "k8s.io/utils/net"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	ddkubev1alpha1 "github.com/ddflare/ddkube/api/v1alpha1"
	"github.com/ddflare/ddkube/internal/dnsmanager"
)

// DNSRegistrationReconciler reconciles a DNSRegistration object
type DNSRegistrationReconciler struct {
	client.Client
	Scheme *runtime.Scheme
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
	if !registration.DeletionTimestamp.IsZero() || registration.Spec.Address == "" {
		return ctrl.Result{}, nil
	}

	manager := r.managerForRegistration(ctx, registration)
	if manager == nil {
		return ctrl.Result{}, nil
	}

	return r.reconcileAddress(ctx, registration, manager)
}

func (r *DNSRegistrationReconciler) reconcileAddress(
	ctx context.Context,
	registration *ddkubev1alpha1.DNSRegistration,
	manager dnsmanager.Manager,
) (ctrl.Result, error) {
	observedIPv4, lookupErr := resolveIPv4(manager, registration.Spec.FQDN)
	if lookupErr != nil {
		return r.saveLookupFailure(ctx, registration, lookupErr)
	}
	return r.reconcileObservedAddress(ctx, registration, observedIPv4)
}

func (r *DNSRegistrationReconciler) reconcileObservedAddress(
	ctx context.Context,
	registration *ddkubev1alpha1.DNSRegistration,
	observedIPv4 net.IP,
) (ctrl.Result, error) {
	desiredIPv4 := parseIPv4(registration.Spec.Address)
	ready := readyConditionForIPv4(observedIPv4, desiredIPv4, registration.Generation)
	return r.saveStatus(ctx, registration, ready, observedIPv4)
}

func (r *DNSRegistrationReconciler) managerForRegistration(
	ctx context.Context,
	registration *ddkubev1alpha1.DNSRegistration,
) dnsmanager.Manager {
	switch registration.Spec.Provider.Type {
	case ddkubev1alpha1.DNSProviderConfigMap:
		return dnsmanager.NewConfigMap(ctx, r.Client, registration)
	default:
		return nil
	}
}

func resolveIPv4(manager dnsmanager.Manager, fqdn string) (net.IP, error) {
	observed, err := manager.Resolve(fqdn)
	if err != nil {
		return nil, err
	}
	return parseIPv4(observed), nil
}

func parseIPv4(address string) net.IP {
	// The CRD accepts IPv4 addresses with leading zeros (192.000.002.010)
	// and IPv4-mapped addresses (::ffff:192.0.2.10). Both represent 192.0.2.10.
	return netutils.ParseIPSloppy(address).To4()
}

func readyConditionForIPv4(observed, desired net.IP, generation int64) metav1.Condition {
	ready := metav1.Condition{
		Type:               "Ready",
		ObservedGeneration: generation,
		Status:             metav1.ConditionFalse,
		Reason:             "AddressMismatch",
		Message:            "Resolved address does not match the desired IPv4 address",
	}
	if observed != nil && observed.Equal(desired) {
		ready.Status = metav1.ConditionTrue
		ready.Reason = "AddressMatches"
		ready.Message = "Resolved address matches the desired IPv4 address"
	}
	return ready
}

func (r *DNSRegistrationReconciler) saveLookupFailure(
	ctx context.Context,
	registration *ddkubev1alpha1.DNSRegistration,
	lookupErr error,
) (ctrl.Result, error) {
	ready := metav1.Condition{
		Type:               "Ready",
		ObservedGeneration: registration.Generation,
		Status:             metav1.ConditionUnknown,
		Reason:             "LookupFailed",
		Message:            fmt.Sprintf("Could not resolve the DNS record: %v", lookupErr),
	}
	return r.saveStatus(ctx, registration, ready, nil)
}

func (r *DNSRegistrationReconciler) saveStatus(
	ctx context.Context,
	registration *ddkubev1alpha1.DNSRegistration,
	ready metav1.Condition,
	observedIPv4 net.IP,
) (ctrl.Result, error) {
	status := &registration.Status
	statusChanged := meta.SetStatusCondition(&status.Conditions, ready)
	if observedIPv4 != nil {
		canonicalAddress := observedIPv4.String()
		if status.LastResolvedAddress != canonicalAddress {
			status.LastResolvedAddress = canonicalAddress
			statusChanged = true
		}
	}

	if statusChanged {
		if err := r.Status().Update(ctx, registration); err != nil {
			return ctrl.Result{}, err
		}
	}

	result := ctrl.Result{}
	if interval := registration.Spec.PollInterval; interval != nil {
		result.RequeueAfter = interval.Duration
	}
	return result, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *DNSRegistrationReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&ddkubev1alpha1.DNSRegistration{}).
		Named("dnsregistration").
		Complete(r)
}
